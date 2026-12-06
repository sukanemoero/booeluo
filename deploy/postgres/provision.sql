-- Processing PostgreSQL privilege provisioning (deploy/postgres/provision.sh;
-- docs/operations.md#processing-database-roles).
--
-- Run by provision.sh with psql as the bootstrap administrator, in ONE
-- transaction (psql --single-transaction, ON_ERROR_STOP): any refusal or
-- failed check rolls everything back, so nothing is half-applied.
--
-- psql variables (set by provision.sh; identifiers validated there):
--   db, schema, migrator, app, adopt ('' = none), apply (true|false),
--   schema_is_public (true|false), lock_key, and in apply mode the role
--   SCRAM-SHA-256 verifiers migrator_pw / app_pw (never plaintext; used only when a role is CREATED;
--   existing roles keep their passwords: provisioning never rotates them).
--
-- Model:
--   migrator  LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION
--             NOBYPASSRLS; CONNECT and CREATE on the database (CREATE only
--             for `migrate -create-schema`); USAGE and CREATE on the schema
--             (owner of a non-public schema); owns every Processing object.
--   app       LOGIN, same attributes; CONNECT; USAGE on the schema and on
--             public; SELECT/INSERT/UPDATE/DELETE on tables, USAGE/SELECT/
--             UPDATE on sequences, EXECUTE on routines, through ALTER DEFAULT
--             PRIVILEGES FOR ROLE migrator, so future migrations need no
--             manual grants. Owns nothing; no DDL, no TRUNCATE.
-- pgvector is created here (CREATE EXTENSION needs the administrator); the
-- migration's own CREATE EXTENSION IF NOT EXISTS is then a no-op.

\set ON_ERROR_STOP on
SET client_min_messages = warning;

-- Role passwords are sent in CREATE ROLE statements: keep failing statements
-- out of the server log (superuser-only settings; skipped otherwise).
SELECT rolsuper AS admin_is_superuser FROM pg_roles WHERE rolname = current_user \gset
\if :admin_is_superuser
SET log_min_error_statement = panic;
SET log_statement = 'none';
\endif

-- Serialize with `migrate` (same database-wide advisory key as its migration
-- lock) and with concurrent provisioning runs; released at COMMIT/ROLLBACK.
SELECT pg_advisory_xact_lock(:lock_key) \g /dev/null

SELECT set_config('booeluo.db', :'db', true), set_config('booeluo.schema', :'schema', true),
       set_config('booeluo.migrator', :'migrator', true), set_config('booeluo.app', :'app', true),
       set_config('booeluo.adopt', :'adopt', true) \g /dev/null

-- Every object of the Processing schema that has an owner of its own
-- (extension members, indexes and table-owned sequences follow their parent),
-- with the statement that hands it to the migrator.
CREATE TEMPORARY VIEW provision_objects AS
WITH s AS (SELECT oid FROM pg_namespace WHERE nspname = current_setting('booeluo.schema'))
SELECT 'relation'::text AS kind, c.oid::regclass::text AS name, pg_get_userbyid(c.relowner)::text AS owner,
       format('ALTER %s %s OWNER TO %I',
              CASE c.relkind WHEN 'v' THEN 'VIEW' WHEN 'm' THEN 'MATERIALIZED VIEW' WHEN 'S' THEN 'SEQUENCE'
                             WHEN 'f' THEN 'FOREIGN TABLE' ELSE 'TABLE' END,
              c.oid::regclass, current_setting('booeluo.migrator')) AS alter_owner
  FROM pg_class c JOIN s ON c.relnamespace = s.oid
 WHERE c.relkind IN ('r', 'p', 'v', 'm', 'S', 'f')
   AND NOT (c.relkind = 'S' AND EXISTS (SELECT 1 FROM pg_depend d
             WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid
               AND d.refclassid = 'pg_class'::regclass AND d.deptype IN ('a', 'i')))
   AND NOT EXISTS (SELECT 1 FROM pg_depend e
             WHERE e.classid = 'pg_class'::regclass AND e.objid = c.oid AND e.deptype = 'e')
UNION ALL
SELECT 'routine', p.oid::regprocedure::text, pg_get_userbyid(p.proowner)::text,
       format('ALTER ROUTINE %s OWNER TO %I', p.oid::regprocedure, current_setting('booeluo.migrator'))
  FROM pg_proc p JOIN s ON p.pronamespace = s.oid
 WHERE NOT EXISTS (SELECT 1 FROM pg_depend e
             WHERE e.classid = 'pg_proc'::regclass AND e.objid = p.oid AND e.deptype = 'e')
UNION ALL
SELECT 'type', t.oid::regtype::text, pg_get_userbyid(t.typowner)::text,
       format('ALTER TYPE %s OWNER TO %I', t.oid::regtype, current_setting('booeluo.migrator'))
  FROM pg_type t JOIN s ON t.typnamespace = s.oid
 WHERE (t.typtype IN ('d', 'e', 'r')
        OR (t.typtype = 'c' AND (SELECT relkind FROM pg_class WHERE oid = t.typrelid) = 'c'))
   AND NOT EXISTS (SELECT 1 FROM pg_depend e
             WHERE e.classid = 'pg_type'::regclass AND e.objid = t.oid AND e.deptype = 'e');

\if :apply
-- Preflight (changes nothing): an existing installation whose objects belong
-- to another role is never taken over implicitly.
DO $preflight$
DECLARE
    v_db      text := current_setting('booeluo.db');
    v_schema  text := current_setting('booeluo.schema');
    v_mig     text := current_setting('booeluo.migrator');
    v_adopt   text := nullif(current_setting('booeluo.adopt'), '');
    v_owner   text;
    v_foreign text;
    v_other   text;
BEGIN
    IF current_database() <> v_db THEN
        RAISE EXCEPTION 'connected to database % but % is configured', current_database(), v_db;
    END IF;
    IF v_adopt IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = v_adopt) THEN
        RAISE EXCEPTION 'ADOPT_OWNER role % does not exist; nothing was changed', v_adopt;
    END IF;
    IF v_schema <> 'public' THEN
        SELECT pg_get_userbyid(nspowner) INTO v_owner FROM pg_namespace WHERE nspname = v_schema;
        IF v_owner IS NOT NULL AND v_owner <> v_mig AND v_owner IS DISTINCT FROM v_adopt THEN
            RAISE EXCEPTION 'schema % is owned by % (not %); nothing was changed', v_schema, v_owner, v_mig
                USING HINT = format('an existing installation is adopted only explicitly: ADOPT_OWNER=%s (docs/operations.md#adopting-an-existing-installation)', v_owner);
        END IF;
    END IF;
    SELECT string_agg(format('%s:%s', owner, n), ', ' ORDER BY owner), string_agg(owner, ',') FILTER (WHERE owner IS DISTINCT FROM v_adopt)
      INTO v_foreign, v_other
      FROM (SELECT owner, count(*) AS n FROM pg_temp.provision_objects WHERE owner <> v_mig GROUP BY owner) o;
    IF v_foreign IS NOT NULL AND v_adopt IS NULL THEN
        RAISE EXCEPTION 'existing installation: objects in schema % are owned by other roles (owner:count %); nothing was changed', v_schema, v_foreign
            USING HINT = 'adopt them explicitly with ADOPT_OWNER=<owner> (ownership moves to the migration role), or keep the legacy superuser mode (docs/operations.md#adopting-an-existing-installation)';
    END IF;
    IF v_other IS NOT NULL THEN
        RAISE EXCEPTION 'objects in schema % are owned by roles other than ADOPT_OWNER=% (owner:count %); nothing was changed', v_schema, v_adopt, v_foreign;
    END IF;
END
$preflight$;

SELECT NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'migrator') AS migrator_new,
       NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'app') AS app_new,
       CASE WHEN EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'migrator') THEN 'exists (password unchanged)' ELSE 'created' END AS migrator_state,
       CASE WHEN EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'app') THEN 'exists (password unchanged)' ELSE 'created' END AS app_state,
       (SELECT count(*) FROM pg_temp.provision_objects WHERE owner <> :'migrator') AS adopt_count \gset

-- Roles: created with the secret file's password; existing roles keep their
-- password (never rotated here) but get the least-privilege attributes.
SELECT format('CREATE ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS INHERIT PASSWORD %L', :'migrator', :'migrator_pw')
 WHERE :'migrator_new'::boolean \gexec
SELECT format('CREATE ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS INHERIT PASSWORD %L', :'app', :'app_pw')
 WHERE :'app_new'::boolean \gexec
SELECT format('ALTER ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS', r)
  FROM unnest(ARRAY[:'migrator', :'app']) AS r \gexec

-- Database.
SELECT format('GRANT CONNECT, CREATE ON DATABASE %I TO %I', :'db', :'migrator') \gexec
SELECT format('GRANT CONNECT ON DATABASE %I TO %I', :'db', :'app') \gexec
SELECT format('REVOKE CREATE ON DATABASE %I FROM %I', :'db', :'app') \gexec
-- Only the Processing logins may connect: PUBLIC's default CONNECT and
-- TEMPORARY are revoked, so other logins on a shared server (for example
-- Moebooru's moebooru_owner/moebooru_app) cannot connect to this database.
SELECT format('REVOKE CONNECT, TEMPORARY ON DATABASE %I FROM PUBLIC', :'db') \gexec

-- pgvector (needs the administrator; a no-op when present).
CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public;

-- Schemas. public holds pgvector and is on every role's search path.
SELECT format('GRANT USAGE ON SCHEMA public TO %I, %I', :'migrator', :'app') \gexec
SELECT format('REVOKE CREATE ON SCHEMA public FROM %I', :'app') \gexec
\if :schema_is_public
SELECT format('GRANT CREATE ON SCHEMA public TO %I', :'migrator') \gexec
\else
SELECT format('CREATE SCHEMA IF NOT EXISTS %I AUTHORIZATION %I', :'schema', :'migrator') \gexec
SELECT format('ALTER SCHEMA %I OWNER TO %I', nspname, :'migrator')
  FROM pg_namespace WHERE nspname = :'schema' AND pg_get_userbyid(nspowner) <> :'migrator' \gexec
SELECT format('GRANT USAGE ON SCHEMA %I TO %I', :'schema', :'app') \gexec
SELECT format('REVOKE CREATE ON SCHEMA %I FROM %I', :'schema', :'app') \gexec
\endif

-- Explicit adoption (ADOPT_OWNER; the preflight allowed only that owner).
SELECT alter_owner FROM pg_temp.provision_objects WHERE owner <> :'migrator' ORDER BY kind DESC, name \gexec

-- Runtime privileges on the existing objects ...
SELECT format('GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA %I TO %I', :'schema', :'app') \gexec
SELECT format('REVOKE TRUNCATE, REFERENCES, TRIGGER ON ALL TABLES IN SCHEMA %I FROM %I', :'schema', :'app') \gexec
SELECT format('GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA %I TO %I', :'schema', :'app') \gexec
SELECT format('GRANT EXECUTE ON ROUTINE %s TO %I', name, :'app')
  FROM pg_temp.provision_objects WHERE kind = 'routine' \gexec
-- ... and on everything the migrator creates later, in any schema.
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %I', :'migrator', :'app') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO %I', :'migrator', :'app') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I GRANT EXECUTE ON ROUTINES TO %I', :'migrator', :'app') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I GRANT USAGE ON SCHEMAS TO %I', :'migrator', :'app') \gexec

\echo provision: migration role :migrator :migrator_state
\echo provision: runtime role :app :app_state
\echo provision: objects adopted from ADOPT_OWNER: :adopt_count
\endif

-- Verification (apply and check): every expectation of the model as one row.
CREATE TEMPORARY VIEW provision_checks AS
WITH r AS (SELECT oid, rolname, rolcanlogin, rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolbypassrls
             FROM pg_roles WHERE rolname IN (current_setting('booeluo.migrator'), current_setting('booeluo.app'))),
     mig AS (SELECT * FROM r WHERE rolname = current_setting('booeluo.migrator')),
     app AS (SELECT * FROM r WHERE rolname = current_setting('booeluo.app')),
     sch AS (SELECT oid, nspname, nspowner FROM pg_namespace WHERE nspname = current_setting('booeluo.schema')),
     pub AS (SELECT oid FROM pg_namespace WHERE nspname = 'public'),
     db  AS (SELECT oid, datdba FROM pg_database WHERE datname = current_database()),
     tbl AS (SELECT c.oid, c.relkind FROM pg_class c JOIN sch ON c.relnamespace = sch.oid WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')),
     dacl AS (SELECT d.defaclobjtype AS objtype, a.privilege_type
                FROM pg_default_acl d, mig, app, LATERAL aclexplode(d.defaclacl) a
               WHERE d.defaclrole = mig.oid AND d.defaclnamespace = 0 AND a.grantee = app.oid)
SELECT 'roles exist and can log in' AS check_name,
       (SELECT count(*) FROM r WHERE rolcanlogin) = 2 AS ok,
       format('%s, %s', current_setting('booeluo.migrator'), current_setting('booeluo.app')) AS detail
UNION ALL
SELECT 'no superuser/createdb/createrole/replication/bypassrls',
       NOT EXISTS (SELECT 1 FROM r WHERE rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls), ''
UNION ALL
SELECT 'no role memberships',
       NOT EXISTS (SELECT 1 FROM pg_auth_members m JOIN r ON m.member = r.oid), 'neither role inherits another role'
UNION ALL
SELECT 'pgvector installed', EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector'), 'extension vector'
UNION ALL
SELECT 'schema exists', EXISTS (SELECT 1 FROM sch), current_setting('booeluo.schema')
UNION ALL
SELECT 'migrator: CONNECT and CREATE on the database',
       EXISTS (SELECT 1 FROM mig, db WHERE has_database_privilege(mig.oid, db.oid, 'CONNECT') AND has_database_privilege(mig.oid, db.oid, 'CREATE')), ''
UNION ALL
SELECT 'migrator: USAGE and CREATE on the schema',
       EXISTS (SELECT 1 FROM mig, sch WHERE has_schema_privilege(mig.oid, sch.oid, 'USAGE') AND has_schema_privilege(mig.oid, sch.oid, 'CREATE')), ''
UNION ALL
SELECT 'migrator: owns the schema (non-public)',
       current_setting('booeluo.schema') = 'public' OR EXISTS (SELECT 1 FROM mig, sch WHERE sch.nspowner = mig.oid), ''
UNION ALL
SELECT 'migrator: owns every Processing object',
       NOT EXISTS (SELECT 1 FROM pg_temp.provision_objects WHERE owner <> current_setting('booeluo.migrator')),
       coalesce((SELECT string_agg(DISTINCT owner, ',') FROM pg_temp.provision_objects WHERE owner <> current_setting('booeluo.migrator')), '')
UNION ALL
SELECT 'app: CONNECT, no CREATE on the database',
       EXISTS (SELECT 1 FROM app, db WHERE has_database_privilege(app.oid, db.oid, 'CONNECT') AND NOT has_database_privilege(app.oid, db.oid, 'CREATE')), ''
UNION ALL
SELECT 'PUBLIC: no CONNECT or TEMPORARY on the database',
       NOT EXISTS (SELECT 1 FROM pg_database d, aclexplode(coalesce(d.datacl, acldefault('d', d.datdba))) a
                   WHERE d.datname = current_database() AND a.grantee = 0 AND a.privilege_type IN ('CONNECT', 'TEMPORARY')),
       'REVOKE CONNECT, TEMPORARY ON DATABASE ... FROM PUBLIC (make processing-db-provision)'
UNION ALL
SELECT 'app: USAGE, no CREATE on the schema and on public',
       EXISTS (SELECT 1 FROM app, sch, pub WHERE has_schema_privilege(app.oid, sch.oid, 'USAGE') AND NOT has_schema_privilege(app.oid, sch.oid, 'CREATE')
                                              AND has_schema_privilege(app.oid, pub.oid, 'USAGE') AND NOT has_schema_privilege(app.oid, pub.oid, 'CREATE')),
       'PUBLIC must not have CREATE on public (REVOKE CREATE ON SCHEMA public FROM PUBLIC)'
UNION ALL
SELECT 'app: owns nothing',
       EXISTS (SELECT 1 FROM app)
       AND NOT EXISTS (SELECT 1 FROM app, pg_class c WHERE c.relowner = app.oid)
       AND NOT EXISTS (SELECT 1 FROM app, pg_proc p WHERE p.proowner = app.oid)
       AND NOT EXISTS (SELECT 1 FROM app, pg_type t WHERE t.typowner = app.oid)
       AND NOT EXISTS (SELECT 1 FROM app, pg_namespace n WHERE n.nspowner = app.oid)
       AND NOT EXISTS (SELECT 1 FROM app, db WHERE db.datdba = app.oid), 'no relation, routine, type, schema or database'
UNION ALL
SELECT 'app: SELECT/INSERT/UPDATE/DELETE on every table, no TRUNCATE/REFERENCES/TRIGGER',
       EXISTS (SELECT 1 FROM app) AND NOT EXISTS (
         SELECT 1 FROM app, tbl WHERE tbl.relkind <> 'S' AND NOT (
           has_table_privilege(app.oid, tbl.oid, 'SELECT') AND has_table_privilege(app.oid, tbl.oid, 'INSERT')
           AND has_table_privilege(app.oid, tbl.oid, 'UPDATE') AND has_table_privilege(app.oid, tbl.oid, 'DELETE')
           AND NOT has_table_privilege(app.oid, tbl.oid, 'TRUNCATE') AND NOT has_table_privilege(app.oid, tbl.oid, 'REFERENCES')
           AND NOT has_table_privilege(app.oid, tbl.oid, 'TRIGGER'))),
       format('%s relation(s)', (SELECT count(*) FROM tbl WHERE relkind <> 'S'))
UNION ALL
SELECT 'app: USAGE/SELECT/UPDATE on every sequence',
       EXISTS (SELECT 1 FROM app) AND NOT EXISTS (
         SELECT 1 FROM app, tbl WHERE tbl.relkind = 'S' AND NOT (
           has_sequence_privilege(app.oid, tbl.oid, 'USAGE') AND has_sequence_privilege(app.oid, tbl.oid, 'SELECT')
           AND has_sequence_privilege(app.oid, tbl.oid, 'UPDATE'))),
       format('%s sequence(s)', (SELECT count(*) FROM tbl WHERE relkind = 'S'))
UNION ALL
SELECT 'default privileges for future migrator objects',
       (SELECT count(*) FROM dacl WHERE objtype = 'r' AND privilege_type IN ('SELECT', 'INSERT', 'UPDATE', 'DELETE')) = 4
       AND NOT EXISTS (SELECT 1 FROM dacl WHERE objtype = 'r' AND privilege_type NOT IN ('SELECT', 'INSERT', 'UPDATE', 'DELETE'))
       AND (SELECT count(*) FROM dacl WHERE objtype = 'S' AND privilege_type IN ('USAGE', 'SELECT', 'UPDATE')) = 3
       AND EXISTS (SELECT 1 FROM dacl WHERE objtype = 'f' AND privilege_type = 'EXECUTE')
       AND EXISTS (SELECT 1 FROM dacl WHERE objtype = 'n' AND privilege_type = 'USAGE')
       AND NOT EXISTS (SELECT 1 FROM dacl WHERE objtype = 'n' AND privilege_type = 'CREATE'),
       'tables, sequences, routines, schemas';

\pset footer off
\pset tuples_only on
\pset format unaligned
\pset fieldsep ' | '
SELECT 'provision: ' || CASE WHEN ok THEN 'ok    ' ELSE 'FAILED' END AS result, check_name, detail FROM pg_temp.provision_checks;

DO $verify$
DECLARE v_failed text;
BEGIN
    SELECT string_agg(check_name, '; ') INTO v_failed FROM pg_temp.provision_checks WHERE NOT ok;
    IF v_failed IS NOT NULL THEN
        RAISE EXCEPTION 'privilege model not satisfied: %', v_failed;
    END IF;
END
$verify$;
