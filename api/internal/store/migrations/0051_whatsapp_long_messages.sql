-- A whole spec pasted into WhatsApp is kept as the web takes one: 20,000
-- characters (store.MaxWhatsAppText, web.MaxMessage), received or held while
-- RAK asks which app it is for. 8,000 before.
ALTER TABLE whatsapp_inbox DROP CONSTRAINT whatsapp_inbox_text_check;
ALTER TABLE whatsapp_inbox ADD CONSTRAINT whatsapp_inbox_text_check
    CHECK (length(text) <= 20000);

ALTER TABLE whatsapp_numbers DROP CONSTRAINT whatsapp_numbers_held_text_check;
ALTER TABLE whatsapp_numbers ADD CONSTRAINT whatsapp_numbers_held_text_check
    CHECK (length(held_text) <= 20000);
