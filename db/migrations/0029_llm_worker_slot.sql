-- Which pool slot ("work#2") made an LLM call, so per-worker profile usage and
-- round-robin spread are auditable per task. Distinct from `worker`, which is
-- the coarse agent lane (worker/planner/judge) the budget ledger groups by.
ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS worker_slot TEXT;
ALTER TABLE llm_records ADD COLUMN IF NOT EXISTS worker_slot TEXT;
CREATE INDEX IF NOT EXISTS idx_llm_usage_task_slot ON llm_usage(task_id, worker_slot);
