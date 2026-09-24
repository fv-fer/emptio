# Data

**One database per service, and one writer per table** — the rule and its
consequences are in [ADR 0001](adr/0001-one-database-per-service.md). These
diagrams are GENERATED from `services/<service>/migrations/*.sql` by
`scripts/gen_erd.py` (`make docs-erd`), and CI fails when the committed file
and the migrations disagree. Do not edit them by hand.

Two table names appear in two databases, and both are projections rather than
copies: `listing_reservations` (the row lives in `listings`; `messaging` keeps
one row per listing whose meaning is its deadline, for the chat freeze) and
`listing_views` (the fact lives in `listings`; `search` keeps a dedupe cache so
"recently viewed" needs no call).

## `auth` — auth-service

Accounts, the tokens behind every link and code the platform sends, and one row per verified sale.

```mermaid
erDiagram
    auth_tokens {
        text id PK
        text user_id
        text purpose
        text token_hash
        text email
        timestamp expires_at
        timestamp used_at
        timestamp created_at
        text phone
        int attempts
    }
    users {
        text id PK
        text email
        text password_hash
        text name
        text google_id
        text facebook_id
        text account_type
        timestamp created_at
        text phone
        timestamp phone_verified_at
        bool show_phone
        text google_email
        timestamp google_linked_at
        text facebook_email
        timestamp facebook_linked_at
        timestamp email_verified_at
        text pending_email
        int token_version
    }
    verified_sales {
        text seller_id PK
        text buyer_id PK
        text listing_id
        timestamp confirmed_at
    }
```

## `listings` — listings

Listings and their lifecycle, the taxonomy and catalogues they reference, and everything that hangs off a listing: views, reports, saves, holds, removals.

```mermaid
erDiagram
    categories {
        text id PK
        text name
        text parent_id FK
        text search_template
        text card_attrs
    }
    category_attributes {
        text category_id PK
        text key PK
        text label
        text type
        bool required
        bool searchable
        text values
        text unit
    }
    category_manufacturers {
        text category_id PK
        bigint manufacturer_id PK
    }
    engines {
        bigint id PK
        bigint model_id FK
        text label
        text generation
        text fuel
        text gearbox
        text drive_type
        int engine_size_cm3
        int power_hp
        int cylinders_count
        float consumption_l100
        int torque_nm
    }
    listing_removals {
        text id PK
        text seller_id
        text listing_id
        timestamp removed_at
    }
    listing_reservations {
        text id PK
        text listing_id FK
        text seller_id
        text buyer_id
        int days
        text status
        text reason
        text source
        bigint price_cents
        timestamp requested_at
        timestamp decided_at
        timestamp ends_at
        timestamp created_at
        timestamp updated_at
    }
    listing_views {
        text listing_id PK
        text user_id PK
        timestamp viewed_at
    }
    listings {
        text id PK
        text seller_id
        text title
        text description
        bigint price_cents
        text condition
        text category_id
        text location_id
        jsonb attributes
        text image_urls
        text status
        timestamp created_at
        timestamp updated_at
        bigint views
        text street
        float pin_lat
        float pin_lon
        text pin_source
        int duration_days
        timestamp expires_at
        timestamp visible_until
        timestamp paused_until
        timestamp sold_at
        timestamp suspended_at
        text suspension_reason
        text sold_to_user_id
        timestamp sale_confirmed_at
        timestamp reserved_until
    }
    locations {
        text id PK
        text type
        text name
        text parent_id FK
        float lat
        float lon
    }
    manufacturers {
        bigint id PK
        text name
        text group_name
    }
    models {
        bigint id PK
        text category_id FK
        bigint manufacturer_id FK
        text name
        int year_start
        int year_end
    }
    reports {
        text id PK
        text listing_id FK
        text reporter_id
        text reason
        timestamp created_at
        text note
    }
    saved_listings {
        text listing_id PK
        text user_id PK
        timestamp saved_at
    }
    streets {
        text id PK
        text city_id FK
        text name
        text name_norm
        float lat
        float lon
        int segment_count
    }
    categories ||--o{ categories : "parent_id"
    categories ||--o{ category_attributes : "category_id"
    categories ||--o{ category_manufacturers : "category_id"
    manufacturers ||--o{ category_manufacturers : "manufacturer_id"
    models ||--o{ engines : "model_id"
    listings ||--o{ listing_reservations : "listing_id"
    listings ||--o{ listing_views : "listing_id"
    locations ||--o{ locations : "parent_id"
    categories ||--o{ models : "category_id"
    manufacturers ||--o{ models : "manufacturer_id"
    listings ||--o{ reports : "listing_id"
    listings ||--o{ saved_listings : "listing_id"
    locations ||--o{ streets : "city_id"
```

## `search` — search-service

The search service's own tables: view counters, affinities, saved searches and their alert bookkeeping. The index itself is a projection, not a table.

```mermaid
erDiagram
    listing_views {
        text listing_id PK
        text user_id PK
        timestamp viewed_at
    }
    saved_searches {
        text id PK
        text user_id
        text name
        text q
        jsonb filters
        text fingerprint
        bool alerts_paused
        timestamp last_checked_at
        int alerts_today
        date alerts_day
        timestamp created_at
        timestamp last_alerted_at
    }
    search_alert_sent {
        text saved_search_id PK
        text listing_id PK
        timestamp sent_at
    }
    user_attr_views {
        text user_id PK
        text category_id PK
        text attr_key PK
        text attr_value PK
        bigint count
    }
    user_category_views {
        text user_id PK
        text category_id PK
        bigint count
    }
    user_location_views {
        text user_id PK
        text location_id PK
        bigint count
    }
```

## `messaging` — messaging-service

Conversations, messages, attachments, read state — and the reservation projection the chat freeze reads.

```mermaid
erDiagram
    attachments {
        text id PK
        text conversation_id FK
        text type
        jsonb keys
        text content_type
        timestamp created_at
    }
    conversation_reads {
        text conversation_id PK
        text user_id PK
        timestamp last_read_at
    }
    conversations {
        text id PK
        text listing_id
        text buyer_id
        text seller_id
        timestamp created_at
    }
    listing_reservations {
        text listing_id PK
        text reservation_id
        text buyer_id
        text seller_id
        timestamp ends_at
        timestamp updated_at
    }
    messages {
        text id PK
        text conversation_id FK
        text sender_id
        text text
        text kind
        text listing_id
        text attachment_id FK
        timestamp created_at
    }
    conversations ||--o{ attachments : "conversation_id"
    conversations ||--o{ conversation_reads : "conversation_id"
    attachments ||--o{ messages : "attachment_id"
    conversations ||--o{ messages : "conversation_id"
```

## `notifications` — notification-service

The delivery log, which is the record of what was sent; preferences, contacts, devices and unsubscribe tokens.

```mermaid
erDiagram
    device_tokens {
        text token PK
        text user_id
        text platform
        timestamp created_at
        timestamp last_seen
    }
    notification_log {
        text id PK
        text request_id
        text user_id
        text channel
        text kind
        text template
        text to_addr
        text dedupe_key
        text status
        int attempts
        text error
        text provider_id
        timestamp created_at
        timestamp sent_at
    }
    notification_prefs {
        text user_id PK
        text kind PK
        text channel PK
        bool enabled
        timestamp updated_at
    }
    unsubscribe_tokens {
        text token PK
        text user_id
        text kind
        timestamp created_at
    }
    user_contacts {
        text user_id PK
        text email
        text name
        timestamp updated_at
    }
```

## `trust` — trust-service

Fraud scores, the category statistics they are compared against, the listings already seen, and the suggestion cache.

```mermaid
erDiagram
    category_stats {
        text category_id PK
        bigint median_price_cents
        int sample_count
    }
    category_suggestion_cache {
        text media_id PK
        text taxonomy_version PK
        text category_id
        float confidence
        text source
        text model
        jsonb alternatives
        timestamp created_at
    }
    scores {
        text listing_id PK
        int score
        jsonb reasons
        text suggested_category
        float confidence
        timestamp created_at
    }
    seen_listings {
        text id PK
        text category_id
        bigint price_cents
        text seller_id
        timestamp created_at
    }
```

## `media` — media-service

One row per uploaded object and the derivatives FFmpeg produced from it.

```mermaid
erDiagram
    media {
        text id PK
        text listing_id
        text orig_key
        text status
        timestamp created_at
    }
```
