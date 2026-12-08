-- 0024: upload receipts by batch (S7a).
--
-- POST /v1/uploads?batch=<label> records a client-chosen batch label on the
-- accepted job so GET /v1/uploads?batch= can resolve which files of a
-- multi-file upload were accepted after a lost response. The label is not
-- part of the request identity (idempotency key and request hash are); it
-- is set once at insert and immutable afterwards, like the request
-- identity columns.
ALTER TABLE jobs
    ADD COLUMN upload_batch text CHECK (upload_batch ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$');

CREATE INDEX jobs_upload_batch_idx ON jobs (principal, upload_batch, created_at DESC, id)
    WHERE upload_batch IS NOT NULL;

CREATE FUNCTION jobs_upload_batch_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.upload_batch IS DISTINCT FROM OLD.upload_batch THEN
        RAISE EXCEPTION 'job upload batch is immutable'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER jobs_upload_batch_no_update
    BEFORE UPDATE OF upload_batch ON jobs
    FOR EACH ROW EXECUTE FUNCTION jobs_upload_batch_immutable();
