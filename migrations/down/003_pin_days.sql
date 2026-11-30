-- SPDX-License-Identifier: Apache-2.0
--
-- Only for the CI step "up, down, up". Never run against a real database.
DROP INDEX IF EXISTS ix_quotes_still_pinned;
ALTER TABLE quotes DROP COLUMN IF EXISTS unpinned_at;
ALTER TABLE group_settings DROP COLUMN IF EXISTS pin_days;
