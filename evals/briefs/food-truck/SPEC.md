# Tacos La Güera

## Overview
Tacos La Güera is a taco truck in Mexico City that parks in a different spot each day. The app shows where the truck is this week and the menu, and takes orders to pick up at the window, so people skip the line. It must show today's location first, in Spanish.

- Business: Tacos La Güera, a taco truck
- Location: Mexico City, Mexico
- Time zone: America/Mexico_City
- Currency: MXN
- Language: Spanish (Mexico)

## Users
- **Customers**: see where the truck is, browse the menu, and order for pickup.
- **Staff**: post the week's locations, see and complete orders, and mark items sold out.

## Pages
### Inicio (`/`)
- **Shows:** today's location (place name, address, hours) with "Abrir en Google Maps", or "Hoy descansamos" on a day off; then the rest of the week's stops.
- **Does:** "Ver menú" goes to the menu.

### Menú (`/menu`)
- **Shows:** tacos, quesadillas, drinks and extras, each with its price and a sold-out mark.
- **Does:** "Agregar" adds an item with a quantity; the order's total stays at the bottom with "Hacer pedido".

### Pedido (`/pedido`)
- **Shows:** the items, the total and a form: name, phone, and a pickup time today in 10-minute steps, during today's hours and at least 15 minutes from now; ordering is closed when the truck is not out today.
- **Does:** "Confirmar" saves it and shows the order's page.

### Mi pedido (`/pedido/:reference`)
- **Shows:** the reference in large type, the items, the total, the pickup time and place, and "Paga en la ventanilla".
- **Does:** shows "¡Listo!" once the staff mark it ready, looking again every 30 seconds.

## Data
### Stop
- `day`: date, required
- `place_name`: text, required
- `address`: text, required
- `opens_at`: time, required
- `closes_at`: time, required
- `maps_url`: web address, optional

### Menu item
- `name`: text, required
- `category`: one of (Tacos, Quesadillas, Bebidas, Extras), required
- `price`: money, required
- `description`: text, optional
- `sold_out`: yes/no, required

### Order
- `reference`: text, required — four digits, easy to call out
- `name`: text, required
- `phone`: phone, required
- `pickup_at`: date and time, required
- `stop_day`: date, required
- `total`: money, required
- `status`: one of (recibido, preparando, listo, entregado, cancelado), required

### Order line
- `order_reference`: text, required
- `item_name`: text, required
- `quantity`: number, required — 1 to 30
- `unit_price`: money, required

## Admin
PIN: 486205
- Set the week's stops, or a day off.
- A live list of today's orders by pickup time, refreshed every 15 seconds; move each to preparando, listo or entregado.
- Mark menu items sold out, and edit the menu.

## Look and feel
- Mood: loud, joyful, street food
- Colours: #E4007C (pink), #FFB400 (marigold), #00A19A (turquoise), #FFF8EC
- Type: a chunky display face for headings, a friendly sans-serif for text
- Words: every word of the app in Spanish; tagline "Los tacos de la esquina, donde sea la esquina"

## Sample content
- Taco al pastor $25, Taco de suadero $25, Taco de bistec $28, Taco de campechano $30
- Quesadilla de queso $35, Quesadilla de flor de calabaza $45
- Agua de horchata $25, Agua de jamaica $25, Refresco $22
- Extra guacamole $15
- Stops this week in Roma Norte, Condesa, Coyoacán, Del Valle and Polanco, with Monday off

## Out of scope
- Paying online: payment at the window.
- Delivery.
- Notifications by text when an order is ready.
