-- Worker/planner run budget default 1200s -> 3600s. A 20 minute run is shorter than
-- one realistic scan (ffuf over a top-1M wordlist at 2 req/s is hours), so every
-- long tool was cut off mid-flight and the intent marked blocked.
ALTER TABLE agents ALTER COLUMN run_seconds SET DEFAULT 3600;
-- Rows nobody tuned are still on the old default; leave deliberate values alone.
UPDATE agents SET run_seconds = 3600 WHERE run_seconds = 1200;
