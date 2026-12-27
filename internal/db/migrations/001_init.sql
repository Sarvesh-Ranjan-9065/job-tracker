CREATE TABLE IF NOT EXISTS applications (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    company      TEXT NOT NULL,
    role         TEXT NOT NULL,
    job_link     TEXT NOT NULL DEFAULT '',
    company_site TEXT NOT NULL DEFAULT '',
    source       TEXT NOT NULL DEFAULT '',
    type         TEXT NOT NULL DEFAULT '' CHECK (type IN ('', 'intern', 'full-time', 'contract', 'freelance')),
    work_mode    TEXT NOT NULL DEFAULT '' CHECK (work_mode IN ('', 'onsite', 'remote', 'hybrid')),
    package      TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'saved' CHECK (
        status IN ('saved', 'applied', 'shortlisted', 'assessment', 'interview', 'offer', 'rejected', 'withdrawn')
    ),
    saved_date   TEXT NOT NULL DEFAULT '',
    applied_date TEXT NOT NULL DEFAULT '',
    expiry_date  TEXT NOT NULL DEFAULT '',
    email_used   TEXT NOT NULL DEFAULT '',
    jd_text      TEXT NOT NULL DEFAULT '',
    notes        TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE IF NOT EXISTS documents (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    application_id INTEGER NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL CHECK (kind IN ('resume', 'cover_letter')),
    pdf_path       TEXT NOT NULL DEFAULT '',
    tex_path       TEXT NOT NULL DEFAULT '',
    content_hash   TEXT NOT NULL DEFAULT '',
    model          TEXT NOT NULL DEFAULT '',
    draft_json     TEXT NOT NULL DEFAULT '{}',
    submitted      INTEGER NOT NULL DEFAULT 0 CHECK (submitted IN (0, 1)),
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- Guarantee at most one submitted resume per application.
CREATE UNIQUE INDEX IF NOT EXISTS idx_documents_one_submitted_resume
    ON documents(application_id)
    WHERE kind = 'resume' AND submitted = 1;

CREATE TABLE IF NOT EXISTS contacts (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    application_id INTEGER NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    role           TEXT NOT NULL DEFAULT '',
    email          TEXT NOT NULL DEFAULT '',
    phone          TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS events (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    application_id    INTEGER NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    type              TEXT NOT NULL CHECK (type IN ('assessment', 'interview', 'deadline')),
    event_time        TEXT NOT NULL,
    link              TEXT NOT NULL DEFAULT '',
    calendar_event_id TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS status_history (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    application_id INTEGER NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    old_status     TEXT NOT NULL DEFAULT '',
    new_status     TEXT NOT NULL CHECK (
        new_status IN ('saved', 'applied', 'shortlisted', 'assessment', 'interview', 'offer', 'rejected', 'withdrawn')
    ),
    changed_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    origin         TEXT NOT NULL DEFAULT 'manual' CHECK (origin IN ('manual', 'email'))
);

-- v2: Gmail read-only polling metadata.
CREATE TABLE IF NOT EXISTS emails (
    id                     INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id             TEXT NOT NULL UNIQUE,
    account                TEXT NOT NULL,
    matched_application_id INTEGER REFERENCES applications(id) ON DELETE SET NULL,
    detected_type          TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_applications_status ON applications(status);
CREATE INDEX IF NOT EXISTS idx_documents_application_id ON documents(application_id);
CREATE INDEX IF NOT EXISTS idx_contacts_application_id ON contacts(application_id);
CREATE INDEX IF NOT EXISTS idx_events_application_id ON events(application_id);
CREATE INDEX IF NOT EXISTS idx_events_event_time ON events(event_time);
CREATE INDEX IF NOT EXISTS idx_status_history_application_id ON status_history(application_id);
