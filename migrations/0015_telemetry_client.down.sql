-- Removes the MCP client counters.
DELETE FROM telemetry_daily WHERE kind = 'client';
ALTER TABLE telemetry_daily DROP CONSTRAINT telemetry_daily_kind_check;
ALTER TABLE telemetry_daily ADD CONSTRAINT telemetry_daily_kind_check
    CHECK (kind IN ('pixel', 'beacon', 'redirect'));
