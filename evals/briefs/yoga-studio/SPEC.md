# Atem Yoga Studio

## Overview
Atem is a small yoga studio in Berlin with one room of 14 mats. The app shows the week's classes and lets people book a mat, with class passes the studio sells at the desk. It must be calm and simple, and in German.

- Business: Atem Yoga Studio
- Location: Berlin, Germany
- Time zone: Europe/Berlin
- Currency: EUR
- Language: German

## Users
- **Students**: see the timetable, book a mat in a class, and cancel.
- **Staff (teachers)**: run the timetable, see who booked, and record pass holders.

## Pages
### Start (`/`)
- **Shows:** the studio's name, a short welcome, the teachers, prices (drop-in and passes) and the address in Prenzlauer Berg.
- **Does:** "Stundenplan" goes to the timetable.

### Stundenplan (`/kurse`)
- **Shows:** the next 14 days of classes by day: time, style, teacher, level and mats left ("Ausgebucht" when full).
- **Does:** tapping a class opens it.

### Kurs (`/kurse/:id`)
- **Shows:** the class's description, teacher, level, length and mats left.
- **Does:** a form for name, email and phone and "Matte buchen", which books a mat if one is left and shows the booking's reference; with a pass number from a pass holder, the class is taken off their pass.

### Buchung (`/buchung/:reference`)
- **Shows:** the class, time and reference, and "Bitte 10 Minuten vorher da sein".
- **Does:** "Stornieren" cancels up to 6 hours before, and gives a class back to a pass.

## Data
### Class
- `style`: one of (Hatha, Vinyasa, Yin, Ashtanga, Prenatal), required
- `teacher`: text, required
- `level`: one of (Anfänger, Alle Level, Fortgeschritten), required
- `starts_at`: date and time, required
- `length_minutes`: number, required
- `mats`: number, required — 1 to 14
- `description`: long text, required

### Booking
- `reference`: text, required — six letters and digits
- `class_id`: number, required
- `name`: text, required
- `email`: email, required
- `phone`: phone, optional
- `pass_number`: text, optional
- `status`: one of (booked, cancelled, attended), required

### Pass
- `pass_number`: text, required — such as P-1042
- `holder_name`: text, required
- `classes_total`: number, required — 5 or 10
- `classes_used`: number, required
- `valid_until`: date, required

## Admin
PIN: 670413
- Add, edit and cancel classes, and repeat one weekly for 12 weeks.
- See each class's bookings and mark people attended.
- Create a pass when one is sold at the desk, and see each pass's classes left.

## Look and feel
- Mood: calm, earthy, a lot of space
- Colours: #6B7F5E (moss), #EDE6DA (linen), #3A3A3A
- Type: a soft serif for headings, a light sans-serif for text
- Words: every word of the app in German; tagline "Atme. Bewege dich. Sei da."

## Sample content
- Teachers: Lena, Jonas, Mira
- Classes every weekday at 7:00, 12:30 and 19:00, and weekends at 10:00, across the five styles, 60 to 90 minutes, 14 mats
- Prices: Drop-in €18, 5er-Karte €80, 10er-Karte €150
- Two passes held by made-up students

## Out of scope
- Selling passes online: passes are sold at the desk.
- Student accounts.
- Video classes and confirmations by email.
