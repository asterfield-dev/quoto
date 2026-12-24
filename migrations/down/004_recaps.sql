-- SPDX-License-Identifier: Apache-2.0
--
-- Only for the CI step "up, down, up". Never run against a real database.
DROP TABLE IF EXISTS recaps;
ALTER TABLE quotes DROP COLUMN IF EXISTS post_reactions;
