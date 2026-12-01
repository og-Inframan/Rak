-- Each app of a project has its own logo and icons, chosen as it is planned:
-- its spec's logos, and the icon each Android app was built with.
--
-- (Numbered 0052: main is at 0051. Renumber this one at merge if another
-- takes 0052: two migrations of one number stop the api at boot.)

-- The logos the design round settled, one of each of the spec's apps:
-- [{app, idea, background, foreground}], app "" the main app.
ALTER TABLE specs ADD COLUMN logos jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(logos) = 'array');

-- What icon an Android app was last built with: a fingerprint of the logo
-- it was given ("letter" where it had none and was drawn a letter), '' for
-- one not built since RAK kept it. The card says a new build is needed
-- where the live app's icon is another.
ALTER TABLE android_apps ADD COLUMN icon text NOT NULL DEFAULT ''
    CHECK (length(icon) <= 64);
