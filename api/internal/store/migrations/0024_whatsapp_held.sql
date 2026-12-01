-- RAK on WhatsApp: a message that describes another app than the one the
-- number's messages go to is held while RAK asks whether to start it as a
-- new app or add it to the current one, so the person taps a button rather
-- than sends it again. One a number, the newest replacing the one before;
-- taken (and forgotten) by the tap, and pruned with the rest.
ALTER TABLE whatsapp_numbers ADD COLUMN held_text text NOT NULL DEFAULT ''
    CHECK (length(held_text) <= 8000);
ALTER TABLE whatsapp_numbers ADD COLUMN held_at timestamptz;
