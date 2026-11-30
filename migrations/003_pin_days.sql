-- SPDX-License-Identifier: Apache-2.0
--
-- How many days a group keeps its quotes pinned, and which quotes the bot has
-- already unpinned. Additive only.
--
-- pin_days NULL means the default (domain.DefaultPinDays), resolved at read
-- time like every other group setting.
ALTER TABLE group_settings ADD COLUMN IF NOT EXISTS pin_days integer;

-- unpinned_at is set once the bot has taken its quote out of the pinned list,
-- or learned there was nothing to take out (the message is gone). A quote with
-- it set is never sent to unpinChatMessage again.
ALTER TABLE quotes ADD COLUMN IF NOT EXISTS unpinned_at timestamp with time zone;

-- The sweep reads a group's published quotes that are still pinned, oldest
-- first. Once the backlog is gone this index holds a few rows per group.
CREATE INDEX IF NOT EXISTS ix_quotes_still_pinned ON quotes (group_id, quote_day)
    WHERE bot_message_id IS NOT NULL AND unpinned_at IS NULL;
