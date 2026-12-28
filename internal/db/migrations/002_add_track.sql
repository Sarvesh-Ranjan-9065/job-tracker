ALTER TABLE applications
    ADD COLUMN track TEXT NOT NULL DEFAULT 'off_campus'
    CHECK (track IN ('on_campus', 'off_campus'));

CREATE INDEX IF NOT EXISTS idx_applications_track ON applications(track);
