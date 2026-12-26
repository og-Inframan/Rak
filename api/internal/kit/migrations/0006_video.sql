-- RAK Kit's video uploads (docs/plans/kit.md): kit_media keeps an MP4 too.
-- Idempotent.
ALTER TABLE kit_media DROP CONSTRAINT IF EXISTS kit_media_content_type_check;
ALTER TABLE kit_media ADD CONSTRAINT kit_media_content_type_check
    CHECK (content_type IN ('image/jpeg', 'image/png', 'video/mp4'));
