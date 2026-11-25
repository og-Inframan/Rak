# Harbour Homes

## Overview
Harbour Homes is a real-estate agent in Dubai who lists apartments and villas for sale and rent. The app shows the listings with filters and lets people ask for a viewing, which the agent follows up. It must make listings easy to filter and each one look its best on a phone.

- Business: Harbour Homes, a real-estate agency
- Location: Dubai, United Arab Emirates
- Time zone: Asia/Dubai
- Currency: AED
- Language: English

## Users
- **Buyers and renters**: browse and filter listings, and ask for a viewing.
- **Staff (agents)**: add and update listings, and work through viewing requests.

## Pages
### Home (`/`)
- **Shows:** the agency's name and tagline, six featured listings, and a search box by area.
- **Does:** the search box and "All listings" go to the listings.

### Listings (`/listings`)
- **Shows:** listings as cards with a photo, price (a month for rent), area, bedrooms, bathrooms and size in square feet.
- **Does:** filters for sale or rent, area, bedrooms (studio to 5+), and a price range; sorting by newest or price; the filters are kept in the page's address.

### Listing (`/listings/:id`)
- **Shows:** the photos as a gallery, price, the details, the description, amenities, and the area with an "Open in Google Maps" link.
- **Does:** "Request a viewing" opens a form for name, phone, email, preferred date and a message, and saves the request; "WhatsApp the agent" opens WhatsApp with the listing's name in the message.

## Data
### Listing
- `title`: text, required
- `kind`: one of (sale, rent), required
- `property_type`: one of (apartment, villa, townhouse, penthouse), required
- `area`: text, required — such as Dubai Marina
- `price`: money, required — a month for rent
- `bedrooms`: number, required — 0 for a studio
- `bathrooms`: number, required
- `size_sqft`: number, required
- `description`: long text, required
- `amenities`: text, optional — separated by commas
- `image_urls`: long text, required — one image address a line, the first the cover
- `featured`: yes/no, required
- `status`: one of (available, under offer, sold, rented), required

### Viewing request
- `listing_id`: number, required
- `name`: text, required
- `phone`: phone, required
- `email`: email, optional
- `preferred_date`: date, required
- `message`: long text, optional
- `status`: one of (new, contacted, viewing booked, closed), required

## Admin
PIN: 461827
- Add, edit and archive listings, and mark them featured, under offer, sold or rented.
- See viewing requests, newest first, with the listing's name, and move each through new, contacted, viewing booked and closed.

## Look and feel
- Mood: premium, airy, coastal
- Colours: #0A2540 (navy), #C9A227 (gold), #F4F7FA
- Type: a modern geometric sans-serif
- Words: tagline "Find your place by the water"; prices as "AED 2,450,000" and "AED 9,500 / month"

## Sample content
- Twelve listings across Dubai Marina, Downtown Dubai, Jumeirah Village Circle, Palm Jumeirah and Business Bay: studios to 4-bedroom villas, for sale from AED 850,000 to AED 12,500,000 and for rent from AED 5,500 to AED 45,000 a month, with photos by address from a free photo site
- A few viewing requests from made-up people

## Out of scope
- Mortgage calculators and payments.
- Agent and buyer accounts.
- Uploading photos: listings use image addresses.
