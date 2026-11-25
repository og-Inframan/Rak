# Bloom Hair Studio

## Overview
Bloom Hair Studio is a small salon in London with three stylists. The app lets clients book a service with a stylist at a free time, and shows the staff the day's bookings. It must never let two clients book the same stylist at the same time.

- Business: Bloom Hair Studio, a hair salon
- Location: London, United Kingdom
- Time zone: Europe/London
- Currency: GBP
- Language: English

## Users
- **Clients**: choose a service, a stylist and a time, and book it; look up or cancel their booking.
- **Staff**: see the week's bookings by stylist, block time off, and keep services and prices current.

## Pages
### Home (`/`)
- **Shows:** the salon's name, a short welcome, opening hours (Tue–Sat 9:00–18:00), the stylists with their photos and specialities, and the address.
- **Does:** "Book an appointment" goes to booking.

### Services (`/services`)
- **Shows:** every service with its length and price: cuts, colour, treatments.
- **Does:** "Book this" starts a booking with the service chosen.

### Book (`/book`)
- **Shows:** three steps on one page: the service, the stylist (or "Anyone available"), then the free times for the next 14 days in 15-minute steps, given the service's length, opening hours, existing bookings and time off.
- **Does:** after a time is chosen, a form for name, phone and email; "Confirm booking" saves it and shows the confirmation. A time taken meanwhile shows "Sorry, that time was just taken" and the free times again.

### Booking (`/booking/:reference`)
- **Shows:** the reference number, service, stylist, date, time, price and "Pay at the salon".
- **Does:** "Cancel booking" cancels it up to 24 hours before its start, after asking to confirm.

### Find my booking (`/find`)
- **Shows:** a form for the reference number and phone number.
- **Does:** opens the booking when both match.

## Data
### Stylist
- `name`: text, required
- `speciality`: text, optional
- `photo_url`: image address, optional
- `active`: yes/no, required

### Service
- `name`: text, required
- `length_minutes`: number, required — 15 to 240, in steps of 15
- `price`: money, required
- `category`: one of (Cut, Colour, Treatment), required

### Booking
- `reference`: text, required — six letters and digits
- `service_name`: text, required
- `stylist_name`: text, required
- `starts_at`: date and time, required
- `ends_at`: date and time, required
- `client_name`: text, required
- `phone`: phone, required
- `email`: email, optional
- `status`: one of (booked, cancelled, completed, no-show), required

### Time off
- `stylist_name`: text, required
- `starts_at`: date and time, required
- `ends_at`: date and time, required
- `reason`: text, optional

## Admin
PIN: 517302
- See the week's bookings by stylist and day, with today first.
- Mark a booking completed or a no-show, or cancel it.
- Block a stylist's time off, and remove it.
- Add, edit and retire services and stylists.

## Look and feel
- Mood: calm, modern, a little luxurious
- Colours: #2E2A39 (aubergine), #E8C4C4 (blush), #FAF7F5 (off-white)
- Type: an elegant thin serif for headings, a light sans-serif for text
- Words: tagline "Hair that feels like you"; the booking button says "Book an appointment"

## Sample content
- Stylists: Amara (colour specialist), Jess (cuts and styling), Theo (men's cuts)
- Women's cut and finish, Cut, 60 min, £55
- Men's cut, Cut, 30 min, £30
- Blow-dry, Cut, 45 min, £35
- Full head colour, Colour, 120 min, £110
- Balayage, Colour, 180 min, £160
- Root touch-up, Colour, 90 min, £75
- Deep conditioning treatment, Treatment, 30 min, £25

## Out of scope
- Deposits or paying when booking: clients pay at the salon.
- Reminders by text or email.
- Client accounts: a booking is found with its reference and phone number.
