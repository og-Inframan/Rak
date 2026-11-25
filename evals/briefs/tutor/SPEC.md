# Maths with Ms. Chen

## Overview
Ms. Chen is a private maths tutor in Toronto who teaches high-school students online and in person. The app lets parents book a one-hour session in one of her open slots and see what each session covers. It must make her weekly availability clear and booking take under a minute.

- Business: Maths with Ms. Chen, private tutoring
- Location: Toronto, Canada
- Time zone: America/Toronto
- Currency: CAD
- Language: English

## Users
- **Parents and students**: see the subjects and prices, book a session, and cancel it.
- **Staff (Ms. Chen)**: set her open slots, see bookings, and note what each session covered.

## Pages
### Home (`/`)
- **Shows:** a short introduction of Ms. Chen, the subjects she teaches, prices, and three parent testimonials.
- **Does:** "Book a session" goes to booking.

### Book (`/book`)
- **Shows:** the subject, online or in person, then her open one-hour slots for the next 3 weeks by week.
- **Does:** a form for the student's name, grade (9 to 12), the parent's name, phone and email, and what to work on; "Book session" saves it and shows the confirmation. A slot is gone once booked.

### Session (`/session/:reference`)
- **Shows:** the reference, subject, date, time, where (online: "a video link will be sent by Ms. Chen", or her address), the price and "Pay by e-transfer after the session".
- **Does:** "Cancel" cancels it up to 24 hours before.

### Progress (`/progress`)
- **Shows:** a form for the student's name and the parent's phone.
- **Does:** lists that student's past sessions with Ms. Chen's notes on each.

## Data
### Subject
- `name`: text, required — such as Grade 11 Functions
- `description`: text, required
- `price_online`: money, required
- `price_in_person`: money, required

### Slot
- `starts_at`: date and time, required
- `ends_at`: date and time, required
- `open`: yes/no, required

### Booking
- `reference`: text, required — six letters and digits
- `slot_starts_at`: date and time, required
- `subject_name`: text, required
- `mode`: one of (online, in person), required
- `student_name`: text, required
- `grade`: number, required — 9 to 12
- `parent_name`: text, required
- `phone`: phone, required
- `email`: email, required
- `focus`: long text, optional
- `status`: one of (booked, cancelled, done), required
- `notes`: long text, optional — Ms. Chen's, after the session

### Testimonial
- `quote`: long text, required
- `author`: text, required

## Admin
PIN: 358614
- Open or close one-hour slots for any day, or the same weekday and time for the next 8 weeks at once.
- See upcoming bookings and cancel one.
- Mark a session done and write notes on what it covered.
- Edit subjects, prices and testimonials.

## Look and feel
- Mood: friendly, encouraging, tidy
- Colours: #3F51B5 (indigo), #FFC107 (amber), #F7F8FC
- Type: a rounded sans-serif throughout
- Words: tagline "Confidence, one problem at a time"

## Sample content
- Subjects: Grade 9 Maths ($55 online, $65 in person), Grade 10 Maths ($55, $65), Grade 11 Functions ($65, $75), Grade 12 Calculus and Vectors ($75, $85)
- Open slots on weekday evenings 16:00–20:00 and Saturday mornings 9:00–12:00
- Testimonials from three parents, first names only

## Out of scope
- Video calls inside the app.
- Paying online.
- Student accounts and homework uploads.
