CREATE TABLE emby_server (
    id TEXT PRIMARY KEY NOT NULL
);
INSERT INTO emby_server (id) VALUES (lower(hex(randomblob(16))));

CREATE TABLE emby_sessions (
    token_hash BLOB PRIMARY KEY NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);
CREATE INDEX emby_sessions_expiry ON emby_sessions(expires_at);
