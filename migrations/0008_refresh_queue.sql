CREATE TABLE refresh_queue (
    library_id TEXT PRIMARY KEY NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    due_at INTEGER NOT NULL,
    generation INTEGER NOT NULL DEFAULT 1,
    scan_id TEXT REFERENCES scans(id) ON DELETE SET NULL,
    claimed_generation INTEGER
);

CREATE TABLE refresh_queue_grants (
    library_id TEXT NOT NULL REFERENCES refresh_queue(library_id) ON DELETE CASCADE,
    key_id TEXT NOT NULL,
    generation INTEGER NOT NULL,
    PRIMARY KEY (library_id, key_id),
    FOREIGN KEY (key_id, library_id) REFERENCES refresh_key_libraries(key_id, library_id) ON DELETE CASCADE
);

CREATE TRIGGER refresh_queue_remove_orphans AFTER DELETE ON refresh_queue_grants
BEGIN
    DELETE FROM refresh_queue WHERE library_id = OLD.library_id
        AND NOT EXISTS (SELECT 1 FROM refresh_queue_grants WHERE library_id = OLD.library_id);
END;

-- Commit the sync request with the catalog, even if the process exits before
-- it can write the external worker's status file.
CREATE TABLE refresh_sync (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    generation INTEGER NOT NULL
);

CREATE TRIGGER refresh_scan_finished AFTER UPDATE OF status ON scans
WHEN NEW.status IN ('completed', 'failed')
    AND EXISTS (SELECT 1 FROM refresh_queue WHERE scan_id = NEW.id)
BEGIN
    INSERT INTO refresh_sync(id, generation)
        SELECT 1, 1 WHERE NEW.status = 'completed'
        ON CONFLICT(id) DO UPDATE SET generation = generation + 1;
    DELETE FROM refresh_queue_grants WHERE library_id = NEW.library_id
        AND NEW.status = 'completed' AND generation <= (SELECT claimed_generation FROM refresh_queue WHERE scan_id = NEW.id);
    UPDATE refresh_queue SET scan_id = NULL, claimed_generation = NULL,
        due_at = CASE WHEN generation = claimed_generation THEN
            CAST(unixepoch('subsec') * 1000 AS INTEGER) + 60000
            ELSE due_at END
        WHERE scan_id = NEW.id;
END;
