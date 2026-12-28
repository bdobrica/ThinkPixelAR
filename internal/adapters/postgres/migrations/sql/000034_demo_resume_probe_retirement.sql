-- The standalone demo can retire its credential-free restore probe and hand
-- the verified claims to a newly admitted Execution on different compute.
ALTER TABLE session_resume_operations
 ADD COLUMN compute_retired_at timestamptz,
 ADD CONSTRAINT resume_retirement_requires_verified_candidate
 CHECK (compute_retired_at IS NULL OR (state IN ('READY','IDLE') AND compute_retired_at >= created_at));

CREATE OR REPLACE FUNCTION enforce_session_resume_operation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'resume history is immutable' USING ERRCODE='23514'; END IF;
 IF (NEW.tenant_id,NEW.operation_id,NEW.session_id,NEW.checkpoint_id,NEW.sandbox_id,NEW.bootstrap_id,NEW.attachment_id,NEW.request_digest,NEW.intent,NEW.intent_digest,NEW.created_at)
 IS DISTINCT FROM (OLD.tenant_id,OLD.operation_id,OLD.session_id,OLD.checkpoint_id,OLD.sandbox_id,OLD.bootstrap_id,OLD.attachment_id,OLD.request_digest,OLD.intent,OLD.intent_digest,OLD.created_at)
 OR NOT (
    (OLD.state='RESUMING' AND NEW.state IN ('READY','IDLE','DEGRADED') AND NOT NEW.cleaned AND NEW.compute_retired_at IS NULL)
 OR (OLD.state='DEGRADED' AND NEW.state=OLD.state AND NOT OLD.cleaned AND NEW.cleaned AND NEW.result=OLD.result AND NEW.observation IS NOT DISTINCT FROM OLD.observation AND NEW.compute_retired_at IS NULL)
 OR (OLD.state IN ('READY','IDLE') AND NEW.state=OLD.state AND NEW.cleaned=OLD.cleaned
     AND NEW.result=OLD.result AND NEW.observation IS NOT DISTINCT FROM OLD.observation
     AND OLD.compute_retired_at IS NULL AND NEW.compute_retired_at IS NOT NULL)) THEN
 RAISE EXCEPTION 'immutable resume identity or illegal transition' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END;
$$;
