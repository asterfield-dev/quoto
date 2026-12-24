-- SPDX-License-Identifier: Apache-2.0
--
-- What the chat thought of the bot's own posts, and the year recaps. Additive
-- only.
--
-- post_reactions is the number of reactions on the bot's post of the quote. NULL
-- means unknown: the quote was posted before the bot counted them.
ALTER TABLE quotes ADD COLUMN IF NOT EXISTS post_reactions integer;

-- One row per group and year. The row is written before the recap is sent, so a
-- restart in the middle never sends a second one.
CREATE TABLE IF NOT EXISTS recaps (
    group_id bigint NOT NULL,
    year integer NOT NULL,
    status character varying NOT NULL,
    bot_message_id bigint,
    payload text,
    operation_error text,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT recaps_pkey PRIMARY KEY (group_id, year),
    CONSTRAINT recaps_group_id_fkey FOREIGN KEY (group_id) REFERENCES core.chat (chat_id)
);
