# Waggly Tails Grooming

## Overview
Waggly Tails is a dog and cat groomer in Portland with two groomers. The app shows grooming packages priced by the pet's size and lets owners book a time, telling the groomer about the pet. It must make the price clear for a pet's size and coat before booking.

- Business: Waggly Tails Grooming, pet grooming
- Location: Portland, Oregon, United States
- Time zone: America/Los_Angeles
- Currency: USD
- Language: English

## Users
- **Pet owners**: choose a package for their pet's size, book a time, and cancel.
- **Staff (groomers)**: see the day's pets, mark them ready for pickup, and manage packages and hours.

## Pages
### Home (`/`)
- **Shows:** the name and tagline, the groomers, hours (Tue–Sat 8:00–17:00), and a gallery of six happy pets by image address.
- **Does:** "Book a groom" goes to booking.

### Packages (`/packages`)
- **Shows:** each package with what it includes and its price for small, medium, large and giant dogs, and cats.
- **Does:** "Book this" starts a booking with the package chosen.

### Book (`/book`)
- **Shows:** the pet (dog or cat, size for a dog), the package with its price and length, the groomer or "Either", and free start times for the next 14 days in 30-minute steps for the package's length (longer for large and giant dogs).
- **Does:** a form for the owner's name, phone and email, and the pet's name, breed, age and notes (temperament, allergies); "Book groom" saves it and shows the confirmation.

### Booking (`/booking/:reference`)
- **Shows:** the reference, the pet, the package, groomer, time, the price, "Pay at pickup", and the status (booked, in the tub, ready for pickup, picked up).
- **Does:** "Cancel" cancels up to 12 hours before.

## Data
### Package
- `name`: text, required
- `includes`: long text, required
- `price_small`: money, required
- `price_medium`: money, required
- `price_large`: money, required
- `price_giant`: money, required
- `price_cat`: money, required
- `length_minutes`: number, required — for a small dog; large and giant dogs take 30 minutes more

### Groomer
- `name`: text, required
- `bio`: text, optional
- `photo_url`: image address, optional

### Booking
- `reference`: text, required — six letters and digits
- `package_name`: text, required
- `pet_kind`: one of (dog, cat), required
- `pet_size`: one of (small, medium, large, giant), optional — for a dog
- `groomer_name`: text, required
- `starts_at`: date and time, required
- `ends_at`: date and time, required
- `owner_name`: text, required
- `phone`: phone, required
- `email`: email, optional
- `pet_name`: text, required
- `breed`: text, optional
- `pet_age`: number, optional
- `notes`: long text, optional
- `price`: money, required
- `status`: one of (booked, in the tub, ready for pickup, picked up, cancelled), required

## Admin
PIN: 594031
- See today's pets by groomer and time, with their notes.
- Move a booking through in the tub, ready for pickup and picked up, or cancel it.
- Block a groomer's time, and edit packages and groomers.

## Look and feel
- Mood: playful, warm, a little goofy
- Colours: #FF8C42 (tangerine), #2D3047 (ink), #FFF4E6 (cream)
- Type: a bubbly rounded sans-serif for headings, a clear sans-serif for text
- Words: tagline "Fresh paws, happy hearts"; paw prints as small decorations

## Sample content
- Bath and Brush: bath, blow-dry, brush, nails, ears; $45 / $55 / $70 / $90 / cat $60; 60 min
- Full Groom: Bath and Brush plus a haircut; $70 / $85 / $105 / $130 / cat $90; 90 min
- Puppy Intro: a gentle first bath and trim for puppies under 6 months; $40 / $45 / $50 / $55 / cat $50; 45 min
- Nail Trim: $15 for any pet; 15 min
- Groomers: Rosie, Diego

## Out of scope
- Paying online.
- Pick-up and drop-off of pets.
- Owner accounts and pet profiles kept between bookings, and texts when a pet is ready.
