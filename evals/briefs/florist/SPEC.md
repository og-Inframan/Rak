# Petal & Stem

## Overview
Petal & Stem is a florist in Melbourne that makes bouquets and arrangements to order and delivers them across the inner suburbs. The app shows the bouquets and takes orders for a delivery day with a card message. It must make choosing a bouquet and writing a card feel lovely.

- Business: Petal & Stem, a florist
- Location: Melbourne, Australia
- Time zone: Australia/Melbourne
- Currency: AUD
- Language: English

## Users
- **Customers**: choose a bouquet and size, write a card, and order for delivery or pickup.
- **Staff**: see orders by delivery day, mark them made and delivered, and manage the bouquets.

## Pages
### Home (`/`)
- **Shows:** the shop's name, a seasonal message, four featured bouquets, delivery areas and the cut-off ("Order by 11:00 for same-day delivery").
- **Does:** "Shop bouquets" goes to the shop.

### Shop (`/shop`)
- **Shows:** bouquets with their photo, name and "from" price, filterable by occasion (Birthday, Sympathy, Romance, Thank you, Just because).
- **Does:** tapping one opens it.

### Bouquet (`/shop/:id`)
- **Shows:** the bouquet's photos, description, flowers used, and three sizes (Classic, Deluxe, Grand) with prices.
- **Does:** choosing a size and "Continue" goes to the order.

### Order (`/order`)
- **Shows:** a form: delivery or pickup, the day (today if before 11:00, up to 30 days ahead, not Sundays), the recipient's name, address and suburb (delivery only, from the delivery areas), the card message (at most 200 characters), and the sender's name, phone and email; the total with the $15 delivery fee.
- **Does:** "Place order" saves it and shows the confirmation with "Pay when we call to confirm".

### Confirmation (`/order/:reference`)
- **Shows:** the reference, the bouquet, size, day, the card message and the total.
- **Does:** nothing more.

## Data
### Bouquet
- `name`: text, required
- `occasion`: one of (Birthday, Sympathy, Romance, Thank you, Just because), required
- `description`: long text, required
- `flowers`: text, required
- `price_classic`: money, required
- `price_deluxe`: money, required
- `price_grand`: money, required
- `image_url`: image address, optional
- `featured`: yes/no, required
- `available`: yes/no, required

### Delivery area
- `suburb`: text, required

### Order
- `reference`: text, required — six letters and digits
- `bouquet_name`: text, required
- `size`: one of (Classic, Deluxe, Grand), required
- `delivery`: yes/no, required
- `day`: date, required
- `recipient_name`: text, required
- `address`: long text, optional — required for delivery
- `suburb`: text, optional
- `card_message`: long text, optional — at most 200 characters
- `sender_name`: text, required
- `phone`: phone, required
- `email`: email, required
- `total`: money, required
- `status`: one of (received, confirmed, made, delivered, cancelled), required

## Admin
PIN: 835206
- See orders by day, today first, with each card message.
- Move an order through confirmed, made and delivered, or cancel it.
- Add and edit bouquets and delivery areas.

## Look and feel
- Mood: soft, romantic, botanical
- Colours: #4A6B4F (sage), #F4D7D7 (petal pink), #FFFBF7
- Type: an elegant script for the name only, a light serif for headings, a clean sans-serif for text
- Words: tagline "Flowers that say it for you"

## Sample content
- Sunrise Roses (Romance) $85 / $120 / $165
- Garden Party (Birthday) $75 / $105 / $145
- Gentle Lilies (Sympathy) $90 / $130 / $180
- Native Wild (Just because) $70 / $100 / $140
- Thank You Tulips (Thank you) $65 / $95 / $130
- Peony Dream (Romance) $95 / $140 / $190
- Delivery areas: Fitzroy, Carlton, Brunswick, Richmond, South Yarra, St Kilda, Northcote, Collingwood

## Out of scope
- Paying online: staff call to confirm and take payment.
- Subscriptions.
- Delivery tracking, and confirmations by text or email.
