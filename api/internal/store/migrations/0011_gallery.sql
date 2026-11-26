-- Built with RAK (rak/docs/plans/live-build/R5.md): every live app of a Free
-- account is shown in RAK's gallery of what it has built. Going paid takes an
-- app out by itself; RAK's staff take one out by hiding it, and the hide
-- sticks whatever plan its owner is on later. NULL is shown; a time is hidden
-- since then. Every project from before reads as shown.
--
-- (Numbered 0011 so it meets none of the other tracks' migrations: 0007 is
-- the build activity's, 0010 the push subscriptions'.)

ALTER TABLE projects ADD COLUMN gallery_hidden_at timestamptz;
