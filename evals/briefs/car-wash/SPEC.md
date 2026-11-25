# SparkleShine Car Wash

## Overview
SparkleShine is a car wash and detailing studio in Mumbai with two wash bays. The app shows the packages for each vehicle type and lets customers book a slot in a bay, so the queue at the gate goes away. It must show only times when a bay is free for the whole package.

- Business: SparkleShine Car Wash, washing and detailing
- Location: Mumbai, India
- Time zone: Asia/Kolkata
- Currency: INR
- Language: English

## Users
- **Customers**: pick a vehicle type and package, book a slot, and check or cancel the booking.
- **Staff**: see the day's bookings by bay, mark cars in and done, and set prices.

## Pages
### Home (`/`)
- **Shows:** the name, hours (every day 8:00–20:00), the packages with prices for hatchbacks, sedans and SUVs, and the address.
- **Does:** "Book a wash" goes to booking.

### Book (`/book`)
- **Shows:** the vehicle type, the package, then free start times for the next 7 days in 30-minute steps, where a bay is free for the package's whole length; two bays, so two cars at once.
- **Does:** a form for name, phone, the car's number plate and model; "Book slot" saves it and shows the confirmation, and a time taken meanwhile shows the free times again.

### Booking (`/booking/:reference`)
- **Shows:** the reference, package, vehicle, date, time, price and "Pay at the studio".
- **Does:** "Cancel" cancels it up to 2 hours before.

## Data
### Package
- `name`: text, required — such as Express Wash
- `description`: long text, required
- `length_minutes`: number, required — in steps of 30
- `price_hatchback`: money, required
- `price_sedan`: money, required
- `price_suv`: money, required

### Booking
- `reference`: text, required — six letters and digits
- `package_name`: text, required
- `vehicle_type`: one of (hatchback, sedan, SUV), required
- `bay`: number, required — 1 or 2
- `starts_at`: date and time, required
- `ends_at`: date and time, required
- `name`: text, required
- `phone`: phone, required
- `plate`: text, required
- `car_model`: text, optional
- `price`: money, required
- `status`: one of (booked, in progress, done, cancelled, no-show), required

## Admin
PIN: 219548
- See today's bookings by bay and time, and the next days.
- Mark a car in progress, done or a no-show, or cancel a booking.
- Edit packages and prices.

## Look and feel
- Mood: fresh, shiny, quick
- Colours: #0077FF (bright blue), #00C2A8 (aqua), #F5FAFF
- Type: a bold rounded sans-serif
- Words: tagline "Drive in dusty, drive out dazzling"

## Sample content
- Express Wash, 30 min, ₹399 / ₹499 / ₹599
- Foam Wash and Vacuum, 60 min, ₹699 / ₹849 / ₹999
- Interior Deep Clean, 90 min, ₹1,499 / ₹1,799 / ₹2,199
- Full Detailing, 180 min, ₹3,499 / ₹3,999 / ₹4,999
- Ceramic Shine, 120 min, ₹2,499 / ₹2,999 / ₹3,499

## Out of scope
- Paying online.
- Pickup and drop of cars.
- Reminders by text or WhatsApp.
