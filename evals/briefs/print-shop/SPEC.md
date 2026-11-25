# Inkwell Print Shop

## Overview
Inkwell is a print shop in Chicago that prints business cards, flyers, posters and banners. The app shows the products with a price calculator and takes quote requests, which the shop answers by phone. It must let a customer see a price instantly for their size, paper and quantity.

- Business: Inkwell Print Shop, printing for small businesses
- Location: Chicago, Illinois, United States
- Time zone: America/Chicago
- Currency: USD
- Language: English

## Users
- **Customers**: work out a price and send a quote request with a link to their design.
- **Staff**: see quote requests, follow them up, and keep the price list current.

## Pages
### Home (`/`)
- **Shows:** the shop's name and tagline, the four product types, turnaround times (standard 3 business days, rush next business day for 50% more), and the address.
- **Does:** each product goes to its page.

### Product (`/products/:slug`)
- **Shows:** the product's description and options: size, paper, sides (one or two), and quantity from a fixed list.
- **Does:** the price updates as options change (base price for the size and paper, times the quantity's multiplier, plus 25% for two sides, plus 50% for rush); "Request a quote" goes to the request with the options filled in.

### Quote request (`/quote`)
- **Shows:** the chosen options and price, and a form: name, business name, phone, email, a link to the design (a web address, such as a shared drive link) and notes.
- **Does:** "Send request" saves it and shows its reference, with "We'll call you within one business day".

## Data
### Product
- `slug`: text, required — such as business-cards
- `name`: text, required
- `description`: long text, required
- `sizes`: text, required — separated by commas
- `papers`: text, required — separated by commas
- `quantities`: text, required — separated by commas

### Price
- `product_slug`: text, required
- `size`: text, required
- `paper`: text, required
- `base_price`: money, required — for the smallest quantity

### Quantity multiplier
- `product_slug`: text, required
- `quantity`: number, required
- `multiplier`: number, required — such as 1.8

### Quote request
- `reference`: text, required — six letters and digits
- `product_name`: text, required
- `options`: long text, required — the size, paper, sides, quantity and rush chosen
- `estimated_price`: money, required
- `name`: text, required
- `business_name`: text, optional
- `phone`: phone, required
- `email`: email, required
- `design_url`: web address, optional
- `notes`: long text, optional
- `status`: one of (new, contacted, quoted, ordered, closed), required

## Admin
PIN: 928374
- See quote requests, newest first, and move each through contacted, quoted, ordered and closed.
- Edit products, prices and quantity multipliers.

## Look and feel
- Mood: crisp, inky, confident
- Colours: #00A3E0 (cyan), #E6007E (magenta), #FFED00 (yellow), #1A1A1A (key black)
- Type: a strong grotesque sans-serif
- Words: tagline "Ink that gets noticed"

## Sample content
- Business cards: 3.5×2 in; 14pt matte or 16pt gloss; 100, 250, 500, 1000; from $25
- Flyers: 4×6, 5×7, 8.5×11 in; 100lb gloss or 80lb matte; 50, 100, 250, 500; from $35
- Posters: 11×17, 18×24, 24×36 in; satin or gloss; 1, 5, 10, 25; from $15
- Banners: 2×4, 3×6, 4×8 ft; 13oz vinyl; 1, 2, 5; from $45

## Out of scope
- Uploading design files: customers share a link.
- Paying online and ordering without a quote.
- Shipping.
