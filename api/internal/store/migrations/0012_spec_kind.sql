-- A spec is a landing page or a web app (the planner's propose_spec kind),
-- which decides how the app is designed: a landing page with the
-- landing-page-design skill, a web app with Impeccable. Every spec from
-- before reads as a web app.
--
-- (Numbered 0012 after the gallery's 0011; 0008 and 0009 are other
-- tracks'.)

ALTER TABLE specs ADD COLUMN kind text NOT NULL DEFAULT 'web_app'
    CHECK (kind IN ('web_app', 'landing_page'));
