# CareWell Family Clinic

## Overview
CareWell Family Clinic is a general practice in Bengaluru with two doctors. The app lets patients request an appointment in a free slot with a doctor, and gives the front desk the day's list. It must be simple enough for older patients and never double-book a doctor.

- Business: CareWell Family Clinic, a general practice
- Location: Bengaluru, India
- Time zone: Asia/Kolkata
- Currency: INR
- Language: English

## Users
- **Patients**: book an appointment, see the clinic's details, and cancel a booking.
- **Staff (front desk)**: see each doctor's day, mark patients arrived or seen, and block a doctor's leave.

## Pages
### Home (`/`)
- **Shows:** the clinic's name, the two doctors with their qualifications and consulting hours, the consultation fee, the address and "Open in Google Maps", and an emergency note: "For emergencies call 108".
- **Does:** "Book an appointment" goes to booking; "Call the clinic" opens the dialler.

### Book (`/book`)
- **Shows:** the doctor, then the next 10 days with free 15-minute slots within that doctor's hours, large and easy to tap.
- **Does:** after a slot is chosen, a form for the patient's name, age, phone and the reason for the visit (a short note); "Book appointment" saves it and shows the confirmation. A slot taken meanwhile shows the free slots again.

### Appointment (`/appointment/:reference`)
- **Shows:** the reference, doctor, date and time, "Please arrive 10 minutes early" and "Pay at the reception".
- **Does:** "Cancel appointment" cancels it, after asking to confirm.

### Find my appointment (`/find`)
- **Shows:** a form for the reference and phone number.
- **Does:** opens the appointment when both match.

## Data
### Doctor
- `name`: text, required
- `qualifications`: text, required
- `days`: text, required — the weekdays they consult, such as Mon–Sat
- `start_time`: time, required
- `end_time`: time, required
- `fee`: money, required

### Appointment
- `reference`: text, required — six letters and digits
- `doctor_name`: text, required
- `starts_at`: date and time, required
- `patient_name`: text, required
- `age`: number, required — 0 to 120
- `phone`: phone, required
- `reason`: long text, optional — at most 300 characters
- `status`: one of (booked, arrived, seen, cancelled, no-show), required

### Leave
- `doctor_name`: text, required
- `date`: date, required
- `note`: text, optional

## Admin
PIN: 603158
- See today's appointments for each doctor, in time order, and the next days.
- Mark a patient arrived, seen or a no-show, or cancel an appointment.
- Block a doctor's day of leave, which removes its slots.
- Edit doctors' hours and fees.

## Look and feel
- Mood: clean, reassuring, very readable
- Colours: #0B6E8A (clinic teal), #FFFFFF, #E9F5F8 (pale teal)
- Type: a large, clear sans-serif; nothing smaller than 17 px
- Words: tagline "Care for the whole family"; the button says "Book an appointment"

## Sample content
- Dr. Ananya Rao, MBBS, MD (General Medicine), Mon–Sat 9:30–13:30, fee ₹500
- Dr. Vikram Shetty, MBBS, DCH (Paediatrics), Mon–Fri 16:00–20:00, fee ₹600
- A few booked appointments for today and tomorrow with made-up patients

## Out of scope
- Medical records, prescriptions and test results.
- Video consultations.
- Paying online, and reminders by text or email.
