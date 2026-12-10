-- The term a user has chosen with /term. It scopes /search, /watch, /unwatch
-- and autocomplete only; the watchlist itself spans every term.
--
-- NULL means "the default term", which moves on by itself as new terms are
-- published, so nobody is left stranded on a finished term.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS selected_term TEXT;
