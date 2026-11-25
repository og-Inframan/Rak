-- Plans and credits (docs/plans/plans-and-credits.md, Kit): each code sent
-- has an ID of its own, which a paid plan's charge for texting it is made once
-- for (credit_entries' ref 'sms', its ref_id this ID). A new send replaces the
-- row's ID with its code's. A row from before has none. Idempotent, so it may
-- be applied again.
ALTER TABLE kit_otp_codes ADD COLUMN IF NOT EXISTS id uuid;
