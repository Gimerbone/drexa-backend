-- KYC: the Submission model maps Didit session columns that no migration created,
-- so every INSERT into kyc_submissions failed and POST /kyc/submit returned 500.
ALTER TABLE kyc_submissions ADD COLUMN IF NOT EXISTS didit_session_id  TEXT NOT NULL DEFAULT '';
ALTER TABLE kyc_submissions ADD COLUMN IF NOT EXISTS didit_session_url TEXT NOT NULL DEFAULT '';
ALTER TABLE kyc_submissions ADD COLUMN IF NOT EXISTS didit_status      TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_kyc_submissions_didit_session_id ON kyc_submissions(didit_session_id);

-- P2P: ads are cancelled with status 'cancelled', which the original CHECK rejected.
ALTER TABLE p2p_advertisements DROP CONSTRAINT IF EXISTS p2p_advertisements_status_check;
ALTER TABLE p2p_advertisements ADD CONSTRAINT p2p_advertisements_status_check
    CHECK (status IN ('active', 'paused', 'completed', 'cancelled'));
