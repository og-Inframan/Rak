# Bright Smile Dental

## Overview
Bright Smile Dental is a dental practice in Manchester with two dentists and a hygienist. The app lists the treatments and fees and lets patients book a check-up, a hygiene visit or an emergency slot. It must keep emergency slots for the same day and make the fees plain.

- Business: Bright Smile Dental, a dental practice
- Location: Manchester, United Kingdom
- Time zone: Europe/London
- Currency: GBP
- Language: English

## Users
- **Patients**: read the treatments and fees, book an appointment, and cancel it.
- **Staff (reception)**: see the day's diary by clinician, and manage clinicians' hours and the fee list.

## Pages
### Home (`/`)
- **Shows:** the practice's name, a welcome, the clinicians with their roles, opening hours (Mon–Fri 8:30–17:30, Sat 9:00–13:00), and "In pain? Book an emergency slot today".
- **Does:** "Book an appointment" and "Emergency appointment" go to booking with the type chosen.

### Treatments (`/treatments`)
- **Shows:** treatments by group (Check-ups, Hygiene, Fillings, Cosmetic) with their fees and a short description each.
- **Does:** nothing more.

### Book (`/book`)
- **Shows:** the type (Check-up 30 min with a dentist, Hygiene 45 min with the hygienist, Emergency 20 min with a dentist), the clinician or "Any", then free start times for the next 21 days; emergency slots only for today and tomorrow, from two kept each morning and afternoon for each dentist.
- **Does:** a form for name, date of birth, phone, email and whether they are a new patient; "Book" saves it and shows the confirmation.

### Appointment (`/appointment/:reference`)
- **Shows:** the reference, type, clinician, date, time and "New patients, please arrive 10 minutes early to fill in a form".
- **Does:** "Cancel" cancels it up to 24 hours before, or says to call the practice.

## Data
### Clinician
- `name`: text, required
- `role`: one of (Dentist, Hygienist), required
- `bio`: text, optional
- `works_on`: text, required — weekdays, such as Mon, Tue, Thu
- `start_time`: time, required
- `end_time`: time, required

### Treatment
- `name`: text, required
- `group`: one of (Check-ups, Hygiene, Fillings, Cosmetic), required
- `fee`: money, required — "from" where it varies
- `description`: text, required

### Appointment
- `reference`: text, required — six letters and digits
- `type`: one of (check-up, hygiene, emergency), required
- `clinician_name`: text, required
- `starts_at`: date and time, required
- `ends_at`: date and time, required
- `patient_name`: text, required
- `date_of_birth`: date, required
- `phone`: phone, required
- `email`: email, optional
- `new_patient`: yes/no, required
- `status`: one of (booked, arrived, completed, cancelled, failed to attend), required

## Admin
PIN: 307516
- See today's diary by clinician, and the coming days.
- Mark a patient arrived, completed or failed to attend, or cancel.
- Block a clinician's time, and edit clinicians' hours.
- Edit the treatments and fees.

## Look and feel
- Mood: bright, gentle, reassuring
- Colours: #00A6A6 (mint teal), #FFFFFF, #FFD166 (sunny yellow for the emergency button)
- Type: a friendly rounded sans-serif
- Words: tagline "Gentle care, brighter smiles"

## Sample content
- Clinicians: Dr. Sarah Okafor (Dentist), Dr. Tom Hughes (Dentist), Emily Park (Hygienist)
- Check-up £45, Child check-up £0, Emergency appointment £60, Hygiene clean £65, White filling from £120, Teeth whitening £350, Composite bonding from £250 a tooth

## Out of scope
- Patient records and X-rays.
- Paying online, and reminders by text or email.
- NHS banding: private fees only.
