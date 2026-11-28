-- Built with RAK (rak/docs/plans/live-build/R5.md): RAK's staff feature an
-- app in the gallery. A featured app is shown whatever plan its owner is on,
-- and comes before the rest; a hide (gallery_hidden_at) still takes it out.
-- NULL is not featured; a time is featured since then. Every project from
-- before reads as not featured.

ALTER TABLE projects ADD COLUMN gallery_featured_at timestamptz;
