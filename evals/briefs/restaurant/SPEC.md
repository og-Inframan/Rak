# Tasca do Bairro

## Overview
Tasca do Bairro is a family restaurant in Lisbon serving Portuguese food. The app shows the menu and takes orders for collection or local delivery, which the kitchen sees as they arrive. It must make the menu look appetising and ordering quick, in Portuguese.

- Business: Tasca do Bairro, a Portuguese restaurant
- Location: Lisbon, Portugal
- Time zone: Europe/Lisbon
- Currency: EUR
- Language: Portuguese (Portugal)

## Users
- **Customers**: browse the menu, order for collection or delivery, and follow their order's status.
- **Staff (kitchen and counter)**: see new orders as they arrive, move them through preparing, ready and done, and keep the menu current.

## Pages
### Início (`/`)
- **Shows:** the restaurant's name, a photo, opening hours (Tue–Sun 12:00–15:00 and 19:00–22:30), the dish of the day, and the address.
- **Does:** "Ver a ementa" goes to the menu; "Ligar" opens the dialler.

### Ementa (`/ementa`)
- **Shows:** dishes by section (Entradas, Pratos, Sobremesas, Bebidas), each with its photo, name, description, price and allergy notes.
- **Does:** "Adicionar" adds a dish with a quantity; the basket and its total stay visible with "Fazer pedido".

### Pedido (`/pedido`)
- **Shows:** the basket, collection or delivery (delivery only within 3 km, with a €2.50 fee, and a minimum order of €15), and a form for name, phone, address (for delivery) and a time slot today in 15-minute steps within opening hours, at least 30 minutes from now.
- **Does:** "Confirmar pedido" saves the order and shows its page.

### Estado do pedido (`/pedido/:reference`)
- **Shows:** the reference, the dishes, the total, "Pagamento na entrega ou no balcão", and the status (recebido, em preparação, pronto, entregue).
- **Does:** updates itself every 30 seconds.

## Data
### Dish
- `name`: text, required
- `section`: one of (Entradas, Pratos, Sobremesas, Bebidas), required
- `description`: long text, optional
- `price`: money, required
- `allergens`: text, optional
- `image_url`: image address, optional
- `available`: yes/no, required
- `dish_of_the_day`: yes/no, required

### Order
- `reference`: text, required — six letters and digits
- `kind`: one of (collection, delivery), required
- `customer_name`: text, required
- `phone`: phone, required
- `address`: long text, optional — required for delivery
- `slot_at`: date and time, required
- `status`: one of (received, preparing, ready, delivered, cancelled), required
- `delivery_fee`: money, required
- `total`: money, required

### Order line
- `order_reference`: text, required
- `dish_name`: text, required
- `quantity`: number, required — 1 to 20
- `unit_price`: money, required

## Admin
PIN: 772940
- A live list of today's orders, newest first, that updates every 15 seconds and shows a count of new ones.
- Move an order to preparing, ready or delivered, or cancel it.
- Mark dishes unavailable or dish of the day, and add or edit dishes.

## Look and feel
- Mood: warm, traditional, Lisbon tiles
- Colours: #1F4E79 (azulejo blue), #F7F1E3 (whitewash), #C0392B (tomato red)
- Type: a classic serif for headings, a readable sans-serif for text
- Words: every word of the app in Portuguese; tagline "Comida de casa, no coração do bairro"

## Sample content
- Caldo verde, Entradas, €4.50
- Pastéis de bacalhau (6), Entradas, €6.00
- Bacalhau à Brás, Pratos, €13.50, dish of the day
- Bitoque, Pratos, €12.00
- Arroz de pato, Pratos, €14.00
- Polvo à lagareiro, Pratos, €18.50
- Pastel de nata, Sobremesas, €1.50
- Arroz doce, Sobremesas, €3.50
- Vinho verde (copo), Bebidas, €3.00

## Out of scope
- Paying online: cash or card on delivery or at the counter.
- Table reservations.
- Delivery tracking on a map, and confirmations by text or email.
