# Crumb & Co.

## Overview
Crumb & Co. is a neighbourhood bakery in Pune that sells bread, cakes and pastries. The app shows the day's menu and lets people order ahead for pickup, so the counter is not crowded in the morning. It must make ordering a cake for tomorrow quick on a phone.

- Business: Crumb & Co., an artisan bakery
- Location: Pune, India
- Time zone: Asia/Kolkata
- Currency: INR
- Language: English

## Users
- **Customers**: look at the menu, order for pickup, and check an order with its reference number.
- **Staff**: see today's and tomorrow's orders, mark them ready or collected, and keep the menu up to date.

## Pages
### Home (`/`)
- **Shows:** the bakery's name and tagline, opening hours (Tue–Sun 7:00–20:00, closed Monday), three featured items, and the address with an "Open in Google Maps" link.
- **Does:** "See the menu" goes to the menu; "Call us" opens the phone dialler.

### Menu (`/menu`)
- **Shows:** every available item grouped by category (Breads, Cakes, Pastries, Cookies), each with its photo, name, description and price; sold-out items are greyed out.
- **Does:** "Add" puts an item in the order with a quantity; the order's total shows at the bottom with "Order for pickup".

### Order (`/order`)
- **Shows:** the items chosen with quantities and the total, and a form: name, phone, pickup date (today after 2 hours from now, or up to 7 days ahead, never a Monday) and pickup time (every 30 minutes within opening hours), and a note.
- **Does:** "Place order" saves it and shows the confirmation page; an empty order cannot be placed.

### Confirmation (`/order/:reference`)
- **Shows:** the reference number, the items, the total, pickup date and time, and "Pay at the counter when you collect".
- **Does:** "Share" copies the page's link.

### Find my order (`/find`)
- **Shows:** a form for the reference number and phone number.
- **Does:** shows the order's status (received, ready, collected, cancelled) when both match.

## Data
### Item
- `name`: text, required — the item's name
- `category`: one of (Breads, Cakes, Pastries, Cookies), required
- `description`: long text, optional
- `price`: money, required
- `image_url`: image address, optional
- `available`: yes/no, required — shown on the menu when yes
- `featured`: yes/no, required — on the home page when yes

### Order
- `reference`: text, required — six letters and digits, shown to the customer
- `customer_name`: text, required
- `phone`: phone, required
- `pickup_at`: date and time, required
- `note`: long text, optional
- `status`: one of (received, ready, collected, cancelled), required
- `total`: money, required
- `created_at`: date and time, required

### Order line
- `order_reference`: text, required — the order it belongs to
- `item_name`: text, required — as it was when ordered
- `quantity`: number, required — 1 to 20
- `unit_price`: money, required — as it was when ordered

## Admin
PIN: 284619
- See orders for today and tomorrow, newest first, with a count of new ones.
- Mark an order ready, collected or cancelled.
- Add, edit and hide menu items, and mark one sold out or featured.

## Look and feel
- Mood: warm, homely, a little rustic
- Colours: #8B4513 (crust brown), #F5E6CC (flour cream), #D9534F (berry red for buttons)
- Type: a friendly serif for headings, a clean sans-serif for text
- Words: tagline "Baked before you wake"; the order button says "Order for pickup"

## Sample content
- Sourdough loaf, Breads, ₹220, featured
- Multigrain bread, Breads, ₹160
- Chocolate truffle cake (500 g), Cakes, ₹650, featured
- Red velvet cake (500 g), Cakes, ₹700
- Butter croissant, Pastries, ₹90, featured
- Almond danish, Pastries, ₹120
- Cinnamon roll, Pastries, ₹110
- Oatmeal raisin cookie, Cookies, ₹60
- Double chocolate cookie, Cookies, ₹70

## Out of scope
- Paying online: customers pay at the counter.
- Delivery: pickup only for now.
- Order confirmations by text message or email.
- Custom cake designs with photos uploaded by the customer.
