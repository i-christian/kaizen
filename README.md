# 🧠 Kaizen - Personal Health Telehealth Platform

**Kaizen** is a modern, scalable, domain-driven mental health telehealth platform connecting individuals and couples with licensed therapists and counselors through:

* Individual and couples therapy session bookings
* Recurring care plans, group/couples sessions, and automated billing via PayChangu
* Questionnaire-driven therapist matching (scoring and ML-assisted ranking)
* Real-time text messaging and LiveKit video/audio consultations
* Structured session notes and follow-up care records

Built with **Go, PostgreSQL, Templ, HTMX, Pgqueue**, and **LiveKit**, Kaizen delivers a fast, private, and reactive care experience without SPA complexity.

---

# ✨ Core Domains

Kaizen is structured using **Domain-Driven Design (DDD)** with clear bounded contexts tailored to mental health care.

| Domain | Responsibility |
| --- | --- |
| Identity | Clients, partners, practitioners, authentication, roles, session state |
| Matching | Intake questionnaires, preference vectors, compatibility scoring & ML ranking |
| Care & Booking | Individual/couples profiles, availability, session scheduling, recurring plans |
| Consultations | LiveKit video/audio rooms and real-time text chat rooms for 1-on-1 & couples |
| Payments | PayChangu one-time & recurring billing, webhooks, payment verification |
| Wallet | Practitioner earnings, payouts, hold/release rules |
| Care Notes | Session summaries, feedback, and follow-up reminders |
| Infrastructure | Notifications, audit trails, background jobs, health checks |

---

# 🧠 Domain Architecture Overview

```mermaid
flowchart TB

subgraph Identity Domain
Users
Roles
Sessions
end

subgraph Matching Domain
IntakeProfiles
MatchPreferences
MatchScores
end

subgraph CareAndBooking Domain
PractitionerProfiles
Availability
Bookings
RecurringPlans
Participants
end

subgraph Consultation Domain
Rooms
TextMessages
VideoSessions
end

subgraph Payments Domain
Payments
Subscriptions
Webhooks
end

subgraph Wallet Domain
Wallets
Earnings
Withdrawals
end

subgraph CareNotes Domain
SessionNotes
Reviews
end

Users --> IntakeProfiles
IntakeProfiles --> MatchScores
PractitionerProfiles --> MatchScores

Users --> PractitionerProfiles
Users --> Participants
PractitionerProfiles --> Bookings
PractitionerProfiles --> Availability

Bookings --> Participants
Bookings --> Payments
Bookings --> Rooms
RecurringPlans --> Bookings
RecurringPlans --> Subscriptions

Rooms --> TextMessages
Rooms --> VideoSessions
Participants --> Rooms

Payments --> Earnings
Subscriptions --> Payments
Earnings --> Wallets
Wallets --> Withdrawals

Bookings --> SessionNotes
Bookings --> Reviews

```

---

# 🏗️ System Architecture Overview

```mermaid
flowchart LR

subgraph Client Layer
Browser[Browser / Mobile Web]
end

subgraph Edge Layer
Proxy[Caddy Reverse Proxy]
end

subgraph Application Layer
API[Go HTTP API<br/>Chi Router]
AuthService
MatchingService
BookingService
ConsultationService
PaymentService
WalletService
NotesService
end

subgraph RealtimeAndMedia
LiveKit[LiveKit Server]
end

subgraph Background Workers
Worker[Pgqueue Workers]
end

subgraph Infrastructure
DB[(PostgreSQL)]
ObjectStorage[(S3 / Object Storage)]
PayChangu[PayChangu API]
end

Browser --> Proxy
Proxy --> API
Browser <--> LiveKit

API --> AuthService
API --> MatchingService
API --> BookingService
API --> ConsultationService
API --> PaymentService
API --> WalletService
API --> NotesService

MatchingService --> DB
ConsultationService --> LiveKit

AuthService --> DB
BookingService --> DB
ConsultationService --> DB
PaymentService --> DB
WalletService --> DB
NotesService --> DB

NotesService --> ObjectStorage
PaymentService --> PayChangu

PaymentService --> Worker
Worker --> DB
Worker --> WalletService

```

---

# 🧩 Therapist Matching Flow (Questionnaire + Scoring / ML Ranking)

Modeled after mental health platforms that pair clients or couples with well-suited practitioners using structured intake answers, hard eligibility filters, and ranked compatibility scores:

```mermaid
sequenceDiagram

participant Client
participant API
participant MatchingService
participant DB

Client->>API: Submit Intake & Therapy Type (Individual / Couples)
API->>MatchingService: Save Intake Profile & Preferences

MatchingService->>DB: Fetch Eligible Practitioners (License, Modalities, Couples Support, Slots)
MatchingService->>MatchingService: Score Compatibility (Specialties, Style, Language, Schedule, ML Ranker)

MatchingService-->>API: Return Ranked Practitioner Matches & Reasons
API-->>Client: Display Matched Therapists

```

* **Eligibility filters:** Therapy format (individual vs. couples), practitioner availability, supported languages, and active status.
* **Compatibility signals:** Presenting concerns, therapeutic modality, communication style, schedule overlap, and historical match outcomes.
* **Model progression:** Start with deterministic weighted feature scoring and `pgvector` or feature tables in PostgreSQL, then evolve into a learned ranking model trained on completed sessions, rebookings, and feedback without changing the `MatchingService` domain boundary.

---

# 💰 Payment & Recurring Billing Flow (PayChangu Integration)

Supports single-session payments as well as recurring care plans (adapted from the recurring-billing pattern used for multi-session/group schedules), covering individual and couples bookings via webhook verification and background ledger updates.

```mermaid
sequenceDiagram

participant Client
participant API
participant PaymentService
participant PayChangu
participant Webhook
participant WalletService
participant DB

Client->>API: Initiate Session or Recurring Plan Payment
API->>PaymentService: Create Payment / Subscription Record
PaymentService->>PayChangu: Create Checkout Session

PayChangu-->>Client: Checkout URL

Client->>PayChangu: Complete Payment

PayChangu->>Webhook: Payment / Renewal Webhook
Webhook->>PaymentService: Verify Signature & Status

PaymentService->>DB: Mark Payment Paid & Update Cycle

PaymentService->>WalletService: Credit Practitioner Earnings
WalletService->>DB: Update Wallet Balance

```

---

# 📅 Therapy Booking & Consultation Flow

```mermaid
sequenceDiagram

participant Client
participant API
participant BookingService
participant PaymentService
participant ConsultationService
participant DB

Client->>API: Select Slot & Care Type (Individual / Couples)
API->>BookingService: Hold Slot & Create Booking (with Participants)

BookingService->>PaymentService: Request Payment
PaymentService->>DB: Create Payment Record
PaymentService-->>Client: Redirect to PayChangu

Client->>PaymentService: Payment Complete
PaymentService->>BookingService: Confirm Booking
BookingService->>DB: Mark Booking Confirmed

Client->>API: Join Session Room
API->>ConsultationService: Issue LiveKit Token & Open Chat
ConsultationService-->>Client: Connect to Chat & LiveKit Room

```

---

# 💬 Text Chat & LiveKit Session Workflow

Supports both 1-on-1 consultations and multi-participant rooms (such as couples therapy with two partners and one therapist):

```mermaid
sequenceDiagram

participant Participants
participant Practitioner
participant API
participant ConsultationService
participant LiveKit
participant DB

Participants->>API: Open Consultation Room
Practitioner->>API: Open Consultation Room

API->>ConsultationService: Authorize Room Participants
ConsultationService->>DB: Load Room & Chat History

Participants->>API: Send Text Message
API->>DB: Persist Message
API-->>Practitioner: Deliver Message

Participants->>LiveKit: Join Audio/Video Track
Practitioner->>LiveKit: Join Audio/Video Track
LiveKit-->>Participants: Stream Media
LiveKit-->>Practitioner: Stream Media

```

---

# 💼 Wallet and Earnings Flow

```mermaid
sequenceDiagram

participant PaymentService
participant WalletService
participant Practitioner
participant DB

PaymentService->>WalletService: Credit Earnings

WalletService->>DB: Create Earnings Record

WalletService->>DB: Update Wallet Balance

Practitioner->>API: Request Withdrawal

WalletService->>DB: Create Withdrawal Request

```

---

# 🧩 Internal Layered Architecture (DDD)

Each domain maintains strict separation between transport, business rules, and persistence:

```mermaid
flowchart TB

Handler[HTTP Handler]
Service[Domain Service]
Repository[Repository]
DB[(PostgreSQL)]

Handler --> Service
Service --> Repository
Repository --> DB

```

---

# 🗄️ Database Domain Model Overview

```mermaid
erDiagram

USERS ||--o{ BOOKINGS : participates_in
USERS ||--|| WALLETS : has
USERS ||--o{ MESSAGES : sends
USERS ||--|| INTAKE_PROFILES : completes

BOOKINGS ||--|| PAYMENTS : paid_by
BOOKINGS ||--|| ROOMS : opens
BOOKINGS ||--o{ SESSION_NOTES : records
BOOKINGS ||--o{ BOOKING_PARTICIPANTS : includes

RECURRING_PLANS ||--o{ BOOKINGS : schedules
RECURRING_PLANS ||--|| SUBSCRIPTIONS : billed_by

PAYMENTS ||--|| EARNINGS : generates

ROOMS ||--o{ MESSAGES : contains

```

---

# 🧵 Background Jobs

Powered by Pgqueue.

| Job | Description |
| --- | --- |
| payments:webhook | Process PayChangu one-time and recurring webhook events |
| subscriptions:renew | Trigger or reconcile recurring care plan billing cycles |
| wallet:credit | Credit practitioner earnings |
| wallet:withdraw | Process payout requests |
| matching:recompute | Refresh practitioner match features and rankings |
| session:remind | Send upcoming session reminders |
| email:send | Deliver transactional notifications |
| storage:cleanup | Clean up expired or orphaned files |

---

# ⚙️ Tech Stack

| Layer | Technology |
| --- | --- |
| Backend | Go |
| Router | Chi |
| Frontend | Templ + HTMX |
| Database | PostgreSQL |
| Queue | Pgqueue |
| Realtime | LiveKit + WebSockets |
| Payments | PayChangu |
| Storage | S3-compatible storage |
| Proxy | Caddy |
| Deployment | Docker |
| Testing | Unit, Integration & E2E suites |

---

# 🔐 Security & Privacy Guarantees

* Secure session management and signed cookies
* Role-based access control (client, partner/participant, practitioner, admin)
* Webhook signature and status verification for one-time and recurring payments
* Scoped access tokens for LiveKit rooms and chat threads across individual and multi-party sessions
* Audit logging for sensitive actions
* Encrypted transport (TLS via Caddy) and access-controlled storage

---

# 🚀 Deployment Architecture

```mermaid
flowchart LR

Internet --> Caddy
Caddy --> App[Go App]
App --> PostgreSQL
App --> Storage
App --> PayChangu
App --> LiveKit

Worker --> PostgreSQL
Worker --> PayChangu

```

---

# 🧠 Domain-Driven Design Principles Used

* Aggregate roots
* Domain services
* Bounded contexts
* Event-driven background jobs
* Explicit domain boundaries

---

# 📈 Future Roadmap

* Mood check-ins and between-session progress tracking
* Crisis resource routing and triage prompts
* Mobile client wrapper
* Additional telehealth specialties beyond mental health

---

