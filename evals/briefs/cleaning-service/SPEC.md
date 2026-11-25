# FreshNest Cleaning

## Overview
FreshNest is a home cleaning service in Singapore with four two-person teams. The app gives an instant price for a home's size and the extras chosen, and books a visit on a day and arrival window with a free team. It must give a clear price before asking for any details.

- Business: FreshNest Cleaning, home cleaning
- Location: Singapore
- Time zone: Asia/Singapore
- Currency: SGD
- Language: English

## Users
- **Customers**: price a clean, book a visit, and look it up or cancel it.
- **Staff (office)**: see visits by day and team, assign teams, and set prices.

## Pages
### Home (`/`)
- **Shows:** the name and tagline, what a standard clean covers, the areas served, and three reviews.
- **Does:** "Get a price" goes to booking.

### Book (`/book`)
- **Shows:** a calculator: the home type (HDB 3-room, HDB 4-room, HDB 5-room, condo 2-bed, condo 3-bed, landed), the clean (standard or deep), and extras (inside the oven, inside the fridge, windows, ironing an hour) with a running price; then days for the next 21 days, each with its free arrival windows (8:00–10:00, 11:00–13:00, 14:00–16:00), a window being free while a team is.
- **Does:** a form for name, phone, email, address and postal code and access notes; "Book visit" saves it and shows the confirmation.

### Visit (`/visit/:reference`)
- **Shows:** the reference, day and window, the home, the clean, extras, the price and "Pay the team after the clean (PayNow or cash)".
- **Does:** "Cancel" cancels up to 24 hours before.

## Data
### Home type
- `name`: text, required
- `standard_price`: money, required
- `deep_price`: money, required

### Extra
- `name`: text, required
- `price`: money, required

### Team
- `name`: text, required — such as Team Orchid
- `active`: yes/no, required

### Visit
- `reference`: text, required — six letters and digits
- `day`: date, required
- `window`: one of (8:00–10:00, 11:00–13:00, 14:00–16:00), required
- `team_name`: text, optional — assigned by the office
- `home_type`: text, required
- `clean`: one of (standard, deep), required
- `extras`: text, optional
- `price`: money, required
- `name`: text, required
- `phone`: phone, required
- `email`: email, required
- `address`: long text, required
- `postal_code`: text, required — six digits
- `access_notes`: long text, optional
- `status`: one of (booked, assigned, done, cancelled), required

## Admin
PIN: 150896
- See visits by day, with the free windows left, and assign a team to each (a team takes one visit a window).
- Mark a visit done, or cancel it.
- Edit home types, extras, prices and teams.

## Look and feel
- Mood: bright, clean, trustworthy
- Colours: #2BB673 (mint green), #0E3B43 (deep teal), #FFFFFF
- Type: a clean geometric sans-serif
- Words: tagline "Come home to fresh"

## Sample content
- HDB 3-room $95 standard, $160 deep; HDB 4-room $110, $185; HDB 5-room $125, $210; condo 2-bed $105, $175; condo 3-bed $125, $210; landed $180, $320
- Extras: inside the oven $25, inside the fridge $20, windows $35, ironing an hour $25
- Teams: Orchid, Lotus, Jasmine, Frangipani
- Three short reviews from made-up customers

## Out of scope
- Paying online.
- Recurring weekly cleans.
- Office cleaning, and reminders by text.
