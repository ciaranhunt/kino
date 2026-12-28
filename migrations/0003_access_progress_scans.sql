CREATE TABLE user_library_grants (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    PRIMARY KEY(user_id, library_id)
);

CREATE TABLE playback_progress (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    media_item_id TEXT NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
    position_ms INTEGER NOT NULL CHECK (position_ms >= 0),
    duration_ms INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    state TEXT NOT NULL CHECK (state IN ('in_progress', 'completed')),
    updated_at TEXT NOT NULL,
    PRIMARY KEY(user_id, media_item_id)
);

CREATE TABLE scans (
    id TEXT PRIMARY KEY NOT NULL,
    library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'completed', 'failed', 'cancelled')),
    started_at TEXT,
    finished_at TEXT,
    files_seen INTEGER NOT NULL DEFAULT 0 CHECK (files_seen >= 0),
    items_created INTEGER NOT NULL DEFAULT 0 CHECK (items_created >= 0),
    items_updated INTEGER NOT NULL DEFAULT 0 CHECK (items_updated >= 0),
    items_removed INTEGER NOT NULL DEFAULT 0 CHECK (items_removed >= 0),
    error_summary TEXT
);

CREATE UNIQUE INDEX scans_one_active_per_library
    ON scans(library_id) WHERE status IN ('queued', 'running');
CREATE INDEX scans_library_started ON scans(library_id, started_at DESC);
