# Meera Joshi Photography

## Overview
Meera Joshi is a wedding and family photographer in Jaipur who wants a page that shows her work and gets couples to message her about their date. It is one page: her best photos, what each package includes and costs, how a shoot works, and a WhatsApp button to ask if a date is free. It must make a couple who lands on it from Instagram want to message her before they leave.

- Business: Meera Joshi Photography, a wedding and family photographer
- Location: Jaipur, India
- Time zone: Asia/Kolkata
- Currency: INR
- Language: English

## Users
- **Couples and families**: see her photos and packages, and message her on WhatsApp to ask about a date.
- **Staff**: none; Meera answers on WhatsApp.

## Pages
### Home (`/`)
- **Shows:** in order: the hero, with the headline "Wedding photos that feel like the day did", the line "Candid wedding and family photography in Jaipur, since 2016", the button "Ask about your date on WhatsApp" and one wide photo; a gallery of nine photos (weddings, pre-wedding shoots, families); the three packages with what each includes and its price; how a shoot works, in three steps (a call to plan, the day itself, the photos within four weeks); the tagline section "Your day, as it felt. Not posed, just kept."; six questions and answers; and the WhatsApp button again, with her phone number and Instagram.
- **Does:** "Ask about your date on WhatsApp" opens WhatsApp to +91 98290 41736 with "Hi Meera, is my date free?" filled in; "Call" opens the phone dialler; the Instagram link opens instagram.com/meerajoshi.photos.

## Data
### Package
- `name`: text, required — Wedding Day, Pre-wedding, or Family
- `price`: money, required
- `includes`: long text, required — what the package gives, one line each
- `hours`: number, required — hours of shooting

### Photo
- `image_url`: image address, required
- `alt`: text, required — what the photo shows
- `kind`: one of (Wedding, Pre-wedding, Family), required

### Question
- `question`: text, required
- `answer`: long text, required

## Admin
None.

## Look and feel
- Mood: warm, calm and personal
- First screen: show her best photo and get a couple to ask about their date
- Used on: phones first; most visitors come from Instagram
- Density: a few big things
- Words: the headline "Wedding photos that feel like the day did", the button "Ask about your date on WhatsApp"

## Sample content
- Wedding Day: ₹85,000 — 10 hours, two photographers, 600 edited photos, an online gallery
- Pre-wedding: ₹28,000 — 3 hours at one place in Jaipur, 120 edited photos
- Family: ₹14,500 — 1.5 hours at home or in a garden, 60 edited photos
- Questions: How far ahead should we book? (Six months for a wedding in the season, Nov–Feb.) Do you travel? (Yes, across Rajasthan; travel is added at cost.) When do we get the photos? (Within four weeks.) Can we get prints? (Yes, an album is ₹12,000.) How do we pay? (A quarter to hold the date, the rest a week before, by UPI or bank transfer.) What if it rains? (We find shelter and keep shooting.)
- Photos: nine from Unsplash, of Indian weddings and families

## Out of scope
- Booking or paying on the page: couples ask on WhatsApp, and Meera confirms.
- A blog, and client galleries behind a sign-in.
- Testimonials, until Meera gives some she may share.
