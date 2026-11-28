# 🌿 Kaizen — Holistic Telehealth & Wellness Platform

**Kaizen** is a modern, scalable, domain-driven telehealth platform connecting individuals, couples, and groups with licensed therapists, nutritionists, fitness coaches, and non-medicinal care practitioners through:

- Individual, couples, and group session bookings across mental health, nutrition, and fitness
- Recurring care plans, async coaching tiers, 1-click practitioner re-matching, and automated billing via PayChangu
- Specialty-aware intake questionnaires, pre-visit triage briefs, and compatibility matching (scoring and ML-assisted ranking)
- Real-time & async text messaging, on-demand queues, and LiveKit video/audio consultations
- Structured session notes, between-session action plans/check-ins, and collaborative care pods

Built with **Go, PostgreSQL, Templ, HTMX, Pgqueue**, and **LiveKit**, Kaizen delivers a fast, private, and reactive care experience without SPA complexity.

---

# ✨ Core Domains

Kaizen is structured using **Domain-Driven Design (DDD)** with clear bounded contexts adaptable to multiple non-medicinal care specialties while keeping the 1-month MVP lean.

| Domain | Responsibility |
| --- | --- |
| Identity | Clients, partners, practitioners, specialties/credentials, authentication, roles, session state |
| Matching | Dynamic intake questionnaires, pre-visit triage summaries, preference vectors, compatibility scoring & ML ranking |
| Care & Booking | Individual/couples/group profiles, care pods, availability, "Available Now" queues, session scheduling, recurring plans & credit transfers |
| Consultations | LiveKit video/audio rooms, on-demand waiting rooms, and async/real-time text chat |
| Payments | PayChangu one-time, recurring plan, and async tier billing, webhooks, payment verification |
| Wallet | Practitioner earnings, payouts, hold/release rules |
| Care Notes | Session summaries, structured pre-visit briefs, homework/habit check-ins, shared care-pod notes, feedback & reminders |
| Infrastructure | Notifications, audit trails, background jobs, health checks, S3/object storage |

---

# 🧠 Domain Architecture Overview

```mermaid
flowchart TB

subgraph Identity Domain
Users
Roles
Sessions
PractitionerCredentials
end

subgraph Matching Domain
IntakeProfiles
MatchPreferences
MatchScores
TriageBriefs
end

subgraph CareAndBooking Domain
PractitionerProfiles
Availability
Bookings
RecurringPlans
Participants
CarePods
end

subgraph Consultation Domain
Rooms
TextMessages
VideoSessions
OnDemandQueue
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
ActionCheckIns
Reviews
end

Users --> IntakeProfiles
IntakeProfiles --> MatchScores
IntakeProfiles --> TriageBriefs
PractitionerProfiles --> MatchScores

Users --> PractitionerProfiles
Users --> Participants
PractitionerProfiles --> Bookings
PractitionerProfiles --> Availability
PractitionerProfiles --> OnDemandQueue

Bookings --> Participants
Bookings --> Payments
Bookings --> Rooms
RecurringPlans --> Bookings
RecurringPlans --> Subscriptions
RecurringPlans --> CarePods

Rooms --> TextMessages
Rooms --> VideoSessions
Participants --> Rooms

Payments --> Earnings
Subscriptions --> Payments
Earnings --> Wallets
Wallets --> Withdrawals

Bookings --> SessionNotes
TriageBriefs --> SessionNotes
SessionNotes --> ActionCheckIns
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
PractitionerProfiles[BookingService] --> ObjectStorage
PaymentService --> PayChangu

PaymentService --> Worker
Worker --> DB
Worker --> WalletService


```

---

# 🧩 Specialty-Aware Matching & Pre-Visit Triage Flow

Pairs individuals, couples, or groups with well-suited practitioners across disciplines using dynamic intake answers, hard eligibility filters, ranked compatibility scores, and pre-session briefs:

```mermaid
sequenceDiagram

participant Client
participant API
participant MatchingService
participant Worker as Pgqueue Worker
participant DB

Client->>API: Submit Dynamic Intake & Care Track (Therapy / Nutrition / Fitness)
API->>MatchingService: Save Intake Profile & Preferences

MatchingService->>DB: Fetch Eligible Practitioners (Discipline, Credentials, Format, Slots)
MatchingService->>MatchingService: Score Compatibility (Goals, Style, Language, Schedule, ML Ranker)

MatchingService-->>API: Return Ranked Practitioner Matches & Reasons
API-->>Client: Display Matched Practitioners & Intro Clips

Client->>API: Confirm Practitioner / Book Session
API->>Worker: Enqueue Triage Brief Generation
Worker->>DB: Compile Pre-Visit Summary for CareNotes


```

* **Dynamic intake forms:** Adapts questions based on selected care track (e.g., mental health modalities, dietary goals/restrictions, fitness level & equipment).
* **Eligibility filters:** Care discipline, session format (1-on-1, couples, group), practitioner availability, supported languages, and active credentials.
* **Compatibility signals:** Presenting goals, coaching/therapeutic style, schedule overlap, and historical outcome ratings.
* **Pre-visit triage briefs:** Generates a clean intake summary (goals, lifestyle metrics, mood/habit logs) inside `CareNotes` before a session starts.
* **Model progression:** Start with deterministic weighted feature scoring and `pgvector` in PostgreSQL, then evolve into a learned ranking model trained on completed sessions, rebookings, and feedback without changing the `MatchingService` domain boundary.

---

# 💰 Payment, Recurring Billing & Async Tier Flow (PayChangu Integration)

Supports single-session payments, recurring care plans, and subscription-based asynchronous text/voice coaching tiers across individual, couples, and group bookings via webhook verification and background ledger updates.

```mermaid
sequenceDiagram

participant Client
participant API
participant PaymentService
participant PayChangu
participant Webhook
participant WalletService
participant DB

Client->>API: Initiate Session, Recurring Plan, or Async Tier Payment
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

# 📅 Therapy & Wellness Booking, Re-Match & Consultation Flow

```mermaid
sequenceDiagram

participant Client
participant API
participant BookingService
participant PaymentService
participant ConsultationService
participant DB

Client->>API: Select Slot or "Available Now" & Care Format
API->>BookingService: Hold Slot / Queue & Create Booking (with Participants)

BookingService->>PaymentService: Request Payment (or Consume Plan Credit)
PaymentService->>DB: Create Payment / Credit Record
PaymentService-->>Client: Redirect to PayChangu (if needed)

Client->>PaymentService: Payment Complete
PaymentService->>BookingService: Confirm Booking
BookingService->>DB: Mark Booking Confirmed

opt Switch Practitioner on Recurring Plan
  Client->>API: Request 1-Click Re-Match
  API->>BookingService: Transfer Unused Credits to New Practitioner
end

Client->>API: Join Session Room
API->>ConsultationService: Issue LiveKit Token & Open Chat
ConsultationService-->>Client: Connect to Chat & LiveKit Room


```

---

# 💬 Async / Real-Time Text Chat & LiveKit Session Workflow

Supports 1-on-1 consultations, multi-participant sessions (couples or group wellness), rapid on-demand check-ins, and subscription-backed asynchronous messaging with guaranteed response windows:

```mermaid
sequenceDiagram

participant Participants
participant Practitioner
participant API
participant ConsultationService
participant LiveKit
participant DB

Participants->>API: Open Consultation or Async Thread
Practitioner->>API: Open Consultation or Async Thread

API->>ConsultationService: Authorize Room / Thread Participants
ConsultationService->>DB: Load Room, Queue State & Message History

Participants->>API: Send Text / Voice Note (Live or Async)
API->>DB: Persist Message & Update SLA Timer
API-->>Practitioner: Deliver Message / Notify

opt Live Audio/Video Consultation
  Participants->>LiveKit: Join Audio/Video Track
  Practitioner->>LiveKit: Join Audio/Video Track
  LiveKit-->>Participants: Stream Media
  LiveKit-->>Practitioner: Stream Media
end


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
RECURRING_PLANS ||--o{ CARE_POD_MEMBERS : coordinates

PAYMENTS ||--|| EARNINGS : generates

ROOMS ||--o{ MESSAGES : contains

SESSION_NOTES ||--o{ ACTION_CHECKINS : assigns


```

---

# 🧵 Background Jobs

Powered by Pgqueue.

| Job | Description |
| --- | --- |
| `payments:webhook` | Process PayChangu one-time, recurring, and async-tier webhook events |
| `subscriptions:renew` | Trigger or reconcile recurring care plan and async tier billing cycles |
| `wallet:credit` | Credit practitioner earnings |
| `wallet:withdraw` | Process payout requests |
| `matching:recompute` | Refresh practitioner match features, embeddings, and rankings |
| `triage:generate` | Build structured pre-visit intake briefs for upcoming sessions |
| `session:remind` | Send upcoming session reminders and between-session action check-in nudges |
| `email:send` | Deliver transactional notifications and async message alerts |
| `storage:cleanup` | Clean up expired, unattached, or orphaned media/files |

---

# ⚙️ Tech Stack

| Layer | Technology |
| --- | --- |
| Backend | Go |
| Router | Chi |
| Frontend | Templ + HTMX |
| Database | PostgreSQL (with `pgvector` support) |
| Queue | Pgqueue |
| Realtime | LiveKit + WebSockets |
| Payments | PayChangu |
| Storage | S3-compatible storage (practitioner intro clips & attachments) |
| Proxy | Caddy |
| Deployment | Docker |
| Testing | Unit, Integration & E2E suites |

---

# 🔐 Security & Privacy Guarantees

* Secure session management and signed cookies
* Role-based and permission-scoped access control (client, partner/participant, practitioner, care-pod member, admin)
* Webhook signature and status verification for one-time, recurring, and async-tier payments
* Scoped access tokens for LiveKit rooms, on-demand queues, and chat threads across individual and multi-party sessions
* Permissioned visibility for shared care-pod notes and pre-visit triage summaries
* Audit logging for sensitive actions
* Encrypted transport (TLS via Caddy) and access-controlled object storage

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
Worker --> Storage


```

---

# 🧠 Domain-Driven Design Principles Used

* Aggregate roots
* Domain services
* Bounded contexts
* Event-driven background jobs
* Explicit domain boundaries

---

# 🗓️ 1-Month MVP Scope vs. Full Roadmap

## 1-Month MVP Focus (Core Loop Ready)

* Identity (clients, practitioners, roles, basic credentials)
* Specialty-aware intake & rule/score-based matching (starting with mental health + extendable specialty metadata)
* Slot booking for 1-on-1 & couples sessions, plus basic recurring plan billing via PayChangu
* LiveKit video/audio rooms + real-time text chat
* Basic `SessionNotes` and practitioner `Wallets` / payout requests
* Schema tables already modeled for care pods, async tiers, triage briefs, action check-ins, intro videos, and on-demand availability so migrations stay additive

## Post-MVP Expansion Roadmap

* **Async Care Tiers:** Subscription-based text/voice check-ins with response SLAs (inspired by Talkspace)
* **Multi-Disciplinary Care Pods:** Shared, permission-controlled progress notes across a client's therapist, dietitian, and trainer (inspired by Firefly Health)
* **Pre-Visit Triage & Action Plans:** Automated intake summaries and between-session habit, mood, nutrition, and workout check-ins attached to `CareNotes` (inspired by K Health & healow)
* **On-Demand Consultations & Intro Clips:** "Available Now" virtual queue for rapid check-ins and 30-second practitioner intro videos in S3 (inspired by Amwell/Teladoc & PlushCare)
* **ML Ranking & Mobile Wrapper:** Train ranking models on session/rebooking/outcome data and wrap the web app for mobile clients

```

---
