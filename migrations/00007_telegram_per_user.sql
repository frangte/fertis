-- +goose Up
-- Telegram alerts go to each user who linked their own chat (one tap on t.me/<bot>?start=<code>,
-- because a bot may only message people who pressed Start), not to one chat id per farm.
ALTER TABLE users ADD COLUMN telegram_chat_id BIGINT;
ALTER TABLE farms DROP COLUMN telegram_chat_id;

-- +goose Down
ALTER TABLE farms ADD COLUMN telegram_chat_id TEXT NOT NULL DEFAULT '';
ALTER TABLE users DROP COLUMN telegram_chat_id;
