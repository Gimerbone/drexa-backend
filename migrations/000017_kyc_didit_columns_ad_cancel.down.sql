UPDATE p2p_advertisements SET status = 'completed' WHERE status = 'cancelled';
ALTER TABLE p2p_advertisements DROP CONSTRAINT IF EXISTS p2p_advertisements_status_check;
ALTER TABLE p2p_advertisements ADD CONSTRAINT p2p_advertisements_status_check
    CHECK (status IN ('active', 'paused', 'completed'));

DROP INDEX IF EXISTS idx_kyc_submissions_didit_session_id;
ALTER TABLE kyc_submissions DROP COLUMN IF EXISTS didit_status;
ALTER TABLE kyc_submissions DROP COLUMN IF EXISTS didit_session_url;
ALTER TABLE kyc_submissions DROP COLUMN IF EXISTS didit_session_id;
