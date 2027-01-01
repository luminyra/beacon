-- The rules of an app that its operators changed. Without a row, those of the
-- deployment configuration hold. The window decides how long touches are kept.
CREATE TABLE beacon_settings (
 app text NOT NULL, env text NOT NULL, revision bigint NOT NULL CHECK(revision>0),
 body jsonb NOT NULL CHECK((body->>'window_days')::int BETWEEN 1 AND 90),
 editor text NOT NULL, updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(app,env)
);
-- Every save, with the rules before and after it.
CREATE TABLE beacon_settings_changes (
 app text NOT NULL, env text NOT NULL, revision bigint NOT NULL,
 actor text NOT NULL, changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 before jsonb NOT NULL, after jsonb NOT NULL,
 PRIMARY KEY(app,env,revision)
);
