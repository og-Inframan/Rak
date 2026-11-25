# Ironside Fitness

## Overview
Ironside Fitness is a community gym in Austin that runs group classes. The app shows the weekly class timetable and lets members reserve a spot in a class until it is full. It must show at a glance how many spots are left in each class.

- Business: Ironside Fitness, a gym with group classes
- Location: Austin, Texas, United States
- Time zone: America/Chicago
- Currency: USD
- Language: English

## Users
- **Members and visitors**: see the timetable, reserve a spot, and cancel it.
- **Staff**: manage classes and the timetable, and see who reserved each class.

## Pages
### Home (`/`)
- **Shows:** the gym's name and tagline, today's remaining classes with spots left, opening hours (Mon–Fri 5:30–22:00, Sat–Sun 7:00–19:00), and membership prices.
- **Does:** "See the timetable" goes to the timetable.

### Timetable (`/classes`)
- **Shows:** the next 7 days of classes by day, each with its time, name, coach, length and "5 spots left" or "Full".
- **Does:** tapping a class opens it; a filter shows one kind of class.

### Class (`/classes/:id`)
- **Shows:** the class's description, coach, time, room and spots left.
- **Does:** a form for name, phone and email and "Reserve my spot", which saves the reservation if a spot is left and shows the reservation's reference; a full class shows "Full" and no form.

### My reservation (`/reservation/:reference`)
- **Shows:** the class, time, coach and reference.
- **Does:** "Cancel" frees the spot up to 2 hours before the class starts.

## Data
### Class type
- `name`: text, required — such as Spin
- `description`: long text, required
- `length_minutes`: number, required

### Session
- `class_name`: text, required
- `coach`: text, required
- `starts_at`: date and time, required
- `room`: text, required
- `capacity`: number, required — 1 to 40

### Reservation
- `reference`: text, required — six letters and digits
- `session_id`: number, required — the session reserved
- `name`: text, required
- `phone`: phone, required
- `email`: email, optional
- `status`: one of (reserved, cancelled, attended), required

### Membership plan
- `name`: text, required
- `price_per_month`: money, required
- `description`: text, required

## Admin
PIN: 940275
- Add, edit and cancel sessions for any day, and repeat a session weekly for 8 weeks.
- See each session's reservations and mark people attended.
- Edit class types and membership plans.

## Look and feel
- Mood: bold, energetic, no-nonsense
- Colours: #111111 (black), #FF5A1F (orange), #F2F2F2 (light grey)
- Type: a heavy condensed sans-serif for headings, a plain sans-serif for text
- Words: tagline "Stronger together"; the reserve button says "Reserve my spot"

## Sample content
- Class types: Spin (45 min), HIIT (30 min), Yoga Flow (60 min), Strength Circuit (50 min), Boxing Basics (45 min)
- Coaches: Marcus, Priya, Dee
- Sessions every weekday at 6:00, 12:15 and 18:30, and Saturday at 9:00 and 10:30, each in Studio A or Studio B, capacity 20
- Plans: Basic $39 a month (gym floor), Unlimited $79 a month (gym and every class), Student $29 a month

## Out of scope
- Paying for memberships online.
- Member accounts and a waitlist for full classes.
- Reminders by text or email.
