-- Per-task worker count. 0 = inherit the global `workers` setting at engine.Run.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS workers INTEGER NOT NULL DEFAULT 0;
