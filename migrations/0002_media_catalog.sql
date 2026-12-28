CREATE TABLE media_items (
    id TEXT PRIMARY KEY NOT NULL,
    library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    parent_id TEXT REFERENCES media_items(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('movie', 'series', 'season', 'episode')),
    title TEXT NOT NULL,
    sort_title TEXT NOT NULL,
    year INTEGER,
    overview TEXT,
    season_number INTEGER CHECK (season_number IS NULL OR season_number >= 0),
    episode_number INTEGER CHECK (episode_number IS NULL OR episode_number >= 0),
    metadata_source TEXT NOT NULL CHECK (metadata_source IN ('filename', 'nfo', 'mixed')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    last_seen_scan_id TEXT
);

CREATE INDEX media_items_library_parent_sort
    ON media_items(library_id, parent_id, sort_title, id);
CREATE INDEX media_items_library_title
    ON media_items(library_id, sort_title, id);

CREATE TABLE media_files (
    id TEXT PRIMARY KEY NOT NULL,
    media_item_id TEXT NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
    relative_path TEXT NOT NULL,
    size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
    modified_at TEXT NOT NULL,
    content_type TEXT NOT NULL,
    etag TEXT NOT NULL,
    UNIQUE(media_item_id, relative_path)
);

CREATE INDEX media_files_item ON media_files(media_item_id);
