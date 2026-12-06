-- booeluo Moebooru database provisioning (P1 B2). Run by provision.sh with
-- the PostgreSQL server's administrative credential, connected to the
-- maintenance database. Idempotent: creates what is missing, never drops,
-- never resets a password, never changes an existing role's attributes or
-- an existing database's owner (it reports a mismatch and fails instead).
--
-- psql variables: db, owner, app (names); passwords arrive as SCRAM-SHA-256
-- verifiers through the environment (\getenv), never as plaintext.
\set ON_ERROR_STOP on
\set QUIET on
\getenv owner_verifier MB_PROVISION_OWNER_VERIFIER
\getenv app_verifier MB_PROVISION_APP_VERIFIER

-- Roles ------------------------------------------------------------------
SELECT format('CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT PASSWORD %L',
              :'owner', :'owner_verifier')
 WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'owner') \gexec
SELECT format('CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT PASSWORD %L',
              :'app', :'app_verifier')
 WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'app') \gexec

-- Existing roles must already have the expected (non-privileged) attributes.
-- (Aggregates always return one row; a NULL result leaves the variable unset.)
SELECT string_agg(rolname, ',') AS bad_roles
  FROM pg_roles
 WHERE rolname IN (:'owner', :'app')
   AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls OR NOT rolcanlogin) \gset
\if :{?bad_roles}
  \echo 'provision: error: role(s)' :bad_roles 'have unexpected attributes (superuser/createdb/createrole/replication/bypassrls or no login); not changed'
  DO $$ BEGIN RAISE EXCEPTION 'provision refused (see the message above)'; END $$;
\endif
-- The runtime role must not inherit the owner's privileges (and vice versa).
SELECT string_agg(m.member::regrole::text || ' in ' || m.roleid::regrole::text, ',') AS bad_members
  FROM pg_auth_members m
 WHERE (m.roleid::regrole::text, m.member::regrole::text) IN ((:'owner', :'app'), (:'app', :'owner')) \gset
\if :{?bad_members}
  \echo 'provision: error: unexpected role membership:' :bad_members '; not changed'
  DO $$ BEGIN RAISE EXCEPTION 'provision refused (see the message above)'; END $$;
\endif

-- Database ----------------------------------------------------------------
SELECT format('CREATE DATABASE %I OWNER %I ENCODING %L TEMPLATE template0', :'db', :'owner', 'UTF8')
 WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = :'db') \gexec
SELECT pg_get_userbyid(datdba) AS dbowner, pg_get_userbyid(datdba) = :'owner' AS owner_ok
  FROM pg_database WHERE datname = :'db' \gset
\if :owner_ok
\else
  \echo 'provision: error: database' :db 'is owned by' :dbowner 'not' :owner '; not changed'
  DO $$ BEGIN RAISE EXCEPTION 'provision refused (see the message above)'; END $$;
\endif
-- Only the two Moebooru roles connect. TEMPORARY: Moebooru's post
-- activation uses a temporary sequence (app/models/post/status_methods.rb).
SELECT format('REVOKE ALL ON DATABASE %I FROM PUBLIC', :'db') \gexec
SELECT format('GRANT CONNECT, TEMPORARY ON DATABASE %I TO %I', :'db', :'app') \gexec

-- Inside the Moebooru database --------------------------------------------
\connect :db
\set ON_ERROR_STOP on
\set QUIET on
-- Moebooru keeps every object in schema public; no other user schema may
-- exist (a schema named like a role would shadow public in "$user",public).
SELECT string_agg(nspname, ',') AS extra_schemas FROM pg_namespace
 WHERE nspname NOT IN ('public', 'information_schema') AND nspname NOT LIKE 'pg\_%' \gset
\if :{?extra_schemas}
  \echo 'provision: error: database' :db 'has schemas other than public:' :extra_schemas
  DO $$ BEGIN RAISE EXCEPTION 'provision refused (see the message above)'; END $$;
\endif
-- PostgreSQL 15+: public is owned by pg_database_owner, so the database
-- owner may create objects there. On a server where it is not, grant the
-- owner role exactly USAGE and CREATE on public.
SELECT (SELECT pg_get_userbyid(nspowner) FROM pg_namespace WHERE nspname = 'public') IN ('pg_database_owner', :'owner') AS public_owned \gset
\if :public_owned
\else
  SELECT format('GRANT USAGE, CREATE ON SCHEMA public TO %I', :'owner') \gexec
\endif
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
SELECT format('GRANT USAGE ON SCHEMA public TO %I', :'app') \gexec

-- Runtime privileges: DML on tables, sequences, functions owned by the
-- owner role, for objects created later (native migrations) and existing ones.
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %I', :'owner', :'app') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO %I', :'owner', :'app') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public GRANT EXECUTE ON FUNCTIONS TO %I', :'owner', :'app') \gexec
SELECT format('GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO %I', :'app') \gexec
SELECT format('GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA public TO %I', :'app') \gexec
SELECT format('GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA public TO %I', :'app') \gexec

-- Objects not owned by the owner role would not be reachable by migrations.
SELECT string_agg(c.relname || ':' || pg_get_userbyid(c.relowner), ',') AS foreign_objects
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = 'public' AND pg_get_userbyid(c.relowner) <> :'owner' \gset
\if :{?foreign_objects}
  \echo 'provision: warning: objects in public not owned by' :owner ':' :foreign_objects
\endif
\echo 'provision: ok: database' :db 'owner' :owner 'runtime' :app
