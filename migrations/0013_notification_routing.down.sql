DROP TABLE notification_runs;
ALTER TABLE notification_channels DROP COLUMN project_ids;
DELETE FROM notification_channels WHERE kind IN ('matrix', 'email');
ALTER TABLE notification_channels DROP CONSTRAINT notification_channels_kind_check;
ALTER TABLE notification_channels ADD CONSTRAINT notification_channels_kind_check
    CHECK (kind IN ('webhook', 'slack', 'discord'));
