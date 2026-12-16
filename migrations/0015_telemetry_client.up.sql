-- MCP client breakdown: a daily count per AI client name (docs/telemetry.md).
ALTER TABLE telemetry_daily DROP CONSTRAINT telemetry_daily_kind_check;
ALTER TABLE telemetry_daily ADD CONSTRAINT telemetry_daily_kind_check
    CHECK (kind IN ('pixel', 'beacon', 'redirect', 'client'));
