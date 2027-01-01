CREATE TABLE refresh_keys (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    token_hash BLOB NOT NULL UNIQUE,
    created_at TEXT NOT NULL
);

CREATE TABLE refresh_key_libraries (
    key_id TEXT NOT NULL REFERENCES refresh_keys(id) ON DELETE CASCADE,
    library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    path TEXT NOT NULL,
    PRIMARY KEY (key_id, library_id),
    UNIQUE (key_id, path)
);
CREATE INDEX refresh_key_libraries_library ON refresh_key_libraries(library_id);
