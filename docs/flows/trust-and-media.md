# Trust and media

How trust-service scores a listing and suggests a category, and how
media-service turns an upload into the derivatives everything else reads.

This is the detail behind the comments in `services/trust-service/` and
`services/media-service/`. It says what is true and why; the code says what it
does.

## The flow at a glance

The picture shows the whole document at once, the event path that ends in a score and a flag on one side, and the upload path that ends in derivatives in MinIO on the other.

```mermaid
flowchart TB
    seller["seller"]
    listings["listings-service"]
    trust["trust-service"]
    heuristic["scorer.Suggest, the title heuristic"]
    vision["vision model machine"]
    media["media-service, POST /api/v1/media multipart, 200 MB cap"]
    ffmpeg["FFmpeg pipeline, thumb 200, web 800, hd 1600, 720p mp4"]
    minio["MinIO media bucket, the original and one object per size"]
    read["GET /api/v1/media/id, public, immutable for a year"]
    postgres["Postgres"]
    redpanda["Redpanda"]
    seller --> trust
    trust --> heuristic
    heuristic --> trust
    trust --> vision
    vision --> trust
    minio --> trust
    trust --> postgres
    trust --> redpanda
    listings --> redpanda
    redpanda --> trust
    seller --> media
    media --> ffmpeg
    ffmpeg --> minio
    media --> postgres
    media --> redpanda
    minio --> read
```

---

## 1. The scoring pipeline

The diagram follows one listing event from the topic, through the five things one call does, to the flag it may publish.

```mermaid
sequenceDiagram
    autonumber
    participant L as listings-service
    participant R as Redpanda
    participant T as trust-service
    participant P as Postgres
    L->>R: listings.created and listings.updated
    R->>T: one group, trust-service, FirstOffset
    T->>P: RecordListing and the category median, one transaction
    P-->>T: CategoryMedian and SellerHourlyCount
    T->>T: scorer.Score sums the v1 rules and their weights
    T->>P: UpsertScore, committed before anything is published
    Note over T: a score is stored for every listing, a flag is not
    T-->>R: trust.flagged at or above model.FlagThreshold, 60
    L->>R: listings.reported, the count computed at publish time
    R->>T: a separate group, trust-service-reports
    Note over T: an exact multiple of REPORTS_THRESHOLD, once per crossing
    T-->>R: trust.flagged with the stored score and the report line
```

trust-service consumes `listings.created` **and** `listings.updated` (one group,
`trust-service`, `FirstOffset`) and scores each listing. An update re-runs the
whole flow: the new price, title and images are scored against the stored
category stats and the score row is overwritten. There is no incremental path,
because a score is cheap and a partial update is a way to be subtly wrong.

One `Process` call does five things:

1. **`RecordListing`** — insert the listing into `seen_listings` and refresh the
   category's median in **one transaction**. Re-delivery of the same listing id
   skips the seen-row insert (`ON CONFLICT (id) DO NOTHING`), so stats are never
   double-counted; the median is recomputed over the same rows and stays stable.
2. **`CategoryMedian`** — the stored median and sample count for the category,
   `(0, 0)` when no sample exists yet.
3. **`SellerHourlyCount`** — the listings that seller posted in the last hour,
   **including the one being scored**, which is why the rule's threshold reads as
   "more than 5".
4. **`scorer.Score`** — the rule set below.
5. **`UpsertScore`**, then the events. The score is committed **before** anything
   is published; publish failures are logged, not fatal (the outbox is deferred
   deliberately).

Scoring is behind the `Scorer` interface (`internal/scorer`), so a model-based
scorer can replace the rules without the service changing — the service only ever
talks to the interface.

### The v1 rules and their weights

`Heuristic` sums these, and each contribution appends a human-readable reason
that ends up in the stored score and in the `trust.flagged` event:

| condition | points |
| --- | --- |
| price below 30% of the category median | +40 |
| a forbidden keyword in title or description | +30 |
| the seller posted more than 5 listings in the last hour | +20 |
| the listing has no images | +10 |

`Stats` fields are **zero when there is no data yet** (the first listing in a
category, a seller with no history), which is why the median rule needs both
`SampleCount > 0` and a non-zero price before it can fire: an absent median must
not read as "everything is suspiciously cheap".

`model.FlagThreshold` is **60**: at or above it, `Process` publishes
`trust.flagged`. Below it, nothing is published — a score is stored for every
listing, flags are not.

The forbidden keywords are phrases that strongly suggest a scam listing
(`western union`, `moneygram`, `bank transfer`, `bitcoin`, `gift card`, `pay
outside`, `urgent sale`, `counterfeit`, `replica`, `free iphone`, …), matched
case-insensitively; the first hit is the one named in the reason.

### Reports escalate once per threshold crossing

`listings.reported` is consumed on a **separate group**
(`trust-service-reports`) so its offsets advance independently of the scoring
group. `OnReport` publishes `trust.flagged` when the report count is an exact
multiple of `REPORTS_THRESHOLD` (default 5; a malformed value falls back to the
default and logs) — that is, once per crossing: 5, 10, 15 reports fire, and 13
fires twice, not thirteen times.

The count itself is computed by **listings-service at publish time** and arrives
in the event, so trust stays stateless with respect to reports: it stores nothing
about who reported what. The event carries the listing's existing stored score
(or `0` on a first-ever flag) plus an appended
`"<n> user reports (<reason>)"` line, so a moderator sees the report alongside
whatever the scorer already thought.

### Degradation

- A listing event that cannot be decoded or processed goes to the DLQ; the two
  topics have **separate DLQ topics and subjects** because their payloads carry
  different schemas (`trust-service-dlq` encodes `listing_event`,
  `trust-service-reports-dlq` encodes `listing_report_event`). A DLQ nobody can
  decode is a DLQ nobody reads.
- A **MinIO client that cannot be built is not fatal**: the media fetcher is left
  nil and image-aware suggestion degrades to the text rules.

---

## 2. The two suggesters, and the confidence rule

The diagram follows one suggest request through the cache, the two suggesters and the decision order that picks between them.

```mermaid
sequenceDiagram
    autonumber
    participant S as seller
    participant T as trust-service
    participant K as the cache
    participant O as MinIO
    participant V as vision model machine
    S->>T: POST /api/v1/trust/suggest, a title OR a media_id
    T->>K: look up media_id and taxonomy version
    Note over K: a hit means the model already looked at this photo
    K-->>T: a hit returns as it was, a failure just logs
    T-->>T: scorer.Suggest on the title, always, matches keywords
    T->>O: mediafetch tries web, then thumb, then the original
    Note over O: no variant at all is just another fetch failure
    O-->>T: the bytes of the first variant that exists
    T->>V: the photo and the leaf list, only when configured
    V-->>T: a category, a confidence and the alternatives
    Note over T,V: a timeout, a 503 and an unreachable host are one thing
    Note over T: no_answer and low_confidence are not errors
    Note over T: unknown_category and any failure keep the heuristic answer
    T-->>T: a category the server was not offered is DISCARDED
    T-->>S: one suggestion, with its source heuristic or vision
    T->>K: every outcome except a failure is cached
    Note over K: written only on paths where the model was actually asked
```

`POST /api/v1/trust/suggest` answers "which category is this?" for the create
flow. Exactly two suggesters run, in this order:

```
heuristic := scorer.Suggest(title)   always, ~0 ms, matches keywords
vision    := the model on the photo  only when configured and there is a photo
```

**Vision wins only when it is confident and names a real leaf.** A keyword hit
with high confidence ("iphone 13" → `electronics`, 0.9) beats a low-confidence
guess from a blurry photo, and a model that invents a category id is discarded
rather than trusted. "Names a real leaf" is checked against the exact list the
model was given.

The HTTP layer requires a **title OR a `media_id`**, not both: the heuristic needs
words, the model needs pixels, and a seller who uploads a photo before typing
anything is the normal case (the wizard uploads first). Requiring the title would
make the photo-only request — the one vision exists for — impossible.

`title`-only is also what the **event path** uses: `Process` calls
`scorer.Suggest` on the title alone, because a listing event has no photo bytes
and fetching them per listing would put object storage inside the scoring path.
The live endpoint is where vision runs, and its answers carry their own source.
The heuristic deliberately ignores the description for the same reason — the
suggest contract is name + photo.

The heuristic's rules are keyword → category id, checked in order with the first
hit winning, against the seeded taxonomy's stable slugs (`electronics`,
`furniture`, `vehicles`, `realestate`, `phones`). No rule matching is
`("", 0)`, a legitimate answer: the seller then picks a category themselves,
exactly as before.

### The decision order, and what each outcome means

1. **The cache** is consulted first, keyed by `(media_id, taxonomy version)`. A
   row there means the model has **already looked at this photo** — two photos of
   the same item, or reopening the wizard, cost nothing. A cached vision answer is
   returned as it was (subject to the same confidence and leaf checks); a cached
   row that says *heuristic* means the model looked and had nothing to add, and
   asking again would burn GPU time to say the same thing. A cache **read failure
   is not fatal**: it logs and goes on to ask the model.
2. **The media fetch.** A failure means the photo is not in object storage yet
   (or the fetcher is misconfigured) — the heuristic answer is still a real
   answer.
3. **The model**, then the outcome is classified:

| outcome | what it means | what is returned |
| --- | --- | --- |
| `error` / `timeout` | the model failed, refused or was slow | the heuristic answer |
| `no_answer` | the model said "I have no idea" — `category_id` empty, a legitimate answer, **not** an error | the heuristic answer |
| `low_confidence` | below `VISION_MIN_CONFIDENCE` | the heuristic answer |
| `unknown_category` | an id that was not in the list it was given | the heuristic answer |
| `ok` | confident and a real leaf | the vision answer |
| `cached` | served from the cache, no model call | whatever the cache holds |

**A wrong suggestion is worse than none**: accepting it is one click, and the
seller then has a listing filed under the wrong category. That is the whole reason
the confidence bar exists.

The `unknown_category` check is repeated in the **service**, not only in the
vision client, because the service is the layer that knows the list — and an
invented id must never reach a seller's listing.

Every outcome except a failure is **cached**, including "the model had nothing to
add": the cache exists to keep a photo away from the GPU twice. The cache write is
deliberately narrow — it happens **only on paths where the model was actually
asked**. Writing such a row when vision is off would freeze a title-less answer
and hand it back after the seller has typed a perfectly good title.

`hasLeaf` is the check itself, and its comment is the rule: an answer outside the
list the model was given is not a category, it is a hallucination.

### What the answer carries

- `source` is `heuristic` or `vision`, and it is the honest field: a UI that showed
  the same chip for both would be telling the seller that a keyword match came from
  their photograph.
- `id` is the **media id** when there is a photo (the suggestion is about that
  photo) and empty for a title-only one, which nothing can accept.
- `path` is the category's human path ("Sport, hobi i slobodno vrijeme >
  Bicikli"), filled from the same leaf list so the UI can show where the
  suggestion lands without asking the taxonomy again.
- `alternatives` are the runner-ups, kept so the UI can offer "nije ovo? onda…".

### Measuring whether it helped

Two counters answer the only question that matters, and both live in the HTTP
layer's path:

- every suggestion served is counted by **source** (`RecordSuggestion`) — that is
  the denominator;
- `POST /api/v1/trust/suggest/{id}/accepted` is the seller saying they **kept** it.

The acceptance endpoint exists because "did the suggestion help?" is not
answerable from the suggestion itself: a model that is right 90% of the time and
ignored is worth less than one that is right 60% of the time and used. It answers
**204 whatever happens** — a metric is never worth an error on a screen, and the
same rule governs the source lookup (a failure logs and returns; an unknown media
counts as `unknown`).

---

## 3. The optional model machine

The diagram shows what is true when the machine is off, what is different when it is down, and the two ways it accepts the token.

```mermaid
sequenceDiagram
    autonumber
    participant C as configuration
    participant T as trust-service
    participant M as vision model machine
    Note over C,T: an empty VISION_URL means vision.New returns a nil client
    T-->>T: the title heuristic answers, nothing else changes
    Note over T: off and down are different, the metrics say which
    Note over T: trust_vision_configured and trust_vision_up together
    T->>M: a health probe against /healthz every 30 seconds
    M-->>T: an answer, so trust_vision_up is 1
    Note over T,M: no answer means the machine is down, not that vision is off
    T->>M: the photo, carrying X-Vision-Token
    T->>M: the photo, carrying an Authorization Bearer header
    M-->>T: the same answer either way
    Note over T,M: a mismatch is a 401 that looks like a broken model
```

Everything about vision has to be true when it is **off**.

- `VISION_URL` empty ⇒ `vision.New` returns a **nil client** ⇒ the service keeps
  answering from the heuristic and nothing else changes. The callers treat a nil
  suggester as "no vision" rather than as an error, which is exactly what a
  deployment without a GPU should get. The service holds three separate optional
  pieces (`vision`, `catalog`, `minConfidence`), and any of them missing means the
  heuristic simply answers as it did before vision existed.
- A **timeout, a 503 from a busy GPU and an unreachable host are all the same
  thing to a seller**: a slightly worse suggestion. Nothing blocks on the model —
  never a spinner a seller is waiting on.
- The metrics pair `trust_vision_configured` and `trust_vision_up` is what
  distinguishes "the feature is off" from "the model machine is down"; a
  30-second health probe against `/healthz` keeps the second one honest, so the
  dashboard shows it before a seller notices. (`trust_vision_up` is 1 only when
  `/healthz` answers; `trust_vision_calls_total` carries the outcome and
  `trust_vision_latency_seconds` the time, with the `cached` outcome deliberately
  not observed in the histogram because nothing was waited for. A metric family
  with no samples is not exported — deliberately, so a panel never looks like it
  has data it does not have.)
- The model server runs on **whatever machine has the GPU**, reachable over the
  LAN; `vision/` in this repository is the half that runs there (`server.py`,
  `ask.py`, its README). This service is the half that runs here.
- The server takes its token **two ways** — `X-Vision-Token` (its own docs) and
  `Authorization: Bearer` (what the Go client and every HTTP library default to).
  A mismatch is a 401 that looks like a broken model, which is why it is worth
  remembering.

### Three decisions baked into the vision client's shape

- **The category list travels with every request.** The taxonomy is seeded data
  that changes; a model server holding its own copy would answer with ids that no
  longer exist. The catalog fetches and caches the leaves, and the model is a pure
  function of `(image, list)`. The client refuses to call with an empty list.
- **base64, not a URL.** A presigned MinIO URL carries the compose-internal host
  (a documented pitfall in this repo) and would need the model PC to reach object
  storage. 100–200 kB of base64 is cheaper than that dependency.
- **A failure is not an answer.** Every error path returns an error and no
  category, so the caller falls back to the title heuristic. An empty
  `category_id` is the one non-error "no": a legitimate "I have no idea".

The client also clamps: confidence and alternative scores are forced into `0..1`,
alternatives are filtered to known leaves and to something other than the chosen
answer, and the list is capped at `top_k` (3 by default). `503`, `401` and `413`
are reported as one error with a truncated body — busy model, bad token, image
too big; all three are the same thing to a seller: no suggestion this time.

### The catalog: a snapshot with a content version

The taxonomy lives in listings-service and changes when the catalogue does.
Rather than a copy baked into the model server or a fetch per suggestion, the
catalog holds a **snapshot with a version**:

- the leaves are re-fetched at most once per **10 minutes**. The taxonomy changes
  a few times a year, a few minutes of staleness costs one wrong leaf at worst,
  and a fetch per suggestion would put listings-service in the path of every photo
  upload;
- the version is a **hash of the leaf list itself**, so it changes exactly when the
  taxonomy does and a cached suggestion can say which taxonomy it was made against
  without anybody having to remember a version number. The leaves are sorted first
  so that an API reordering its rows does not produce a new version;
- a fetch failure with a **warm** snapshot keeps serving the snapshot: a model
  asking about a taxonomy that is ten minutes old is better than a seller getting
  no suggestion because listings-service blinked. With no snapshot at all the
  error stands;
- a leaf is a category no other category names as its parent, and it is sent with
  its **full path** — the model is told the path, not just the name, because
  "Bicikli" alone is ambiguous in a catalogue that also sells bicycle parts. The
  walk up `parent_id` stops if it revisits a node, rather than looping forever on
  a cycle in the data;
- an empty taxonomy is an **error**, not an empty list: choosing from nothing is
  not a suggestion.

---

## 4. Upload → derivatives → MinIO

`media-service` is the only writer of the `media` bucket, and everything that
reads listing images reads it through the keys it produces.

### The upload

`POST /api/v1/media` is a multipart form (200 MB cap, the same limit chat uses)
with the file in `file` and the target listing in an optional `listing_id`:
**pre-creation uploads have no listing yet**, and the client attaches the returned
URLs to the listing when it is created.

The service then:

1. runs the shared FFmpeg processor (`internal/pkg/media`, so the same pipeline
   serves chat attachments and listing media);
2. stores the **original** and the derivatives under known keys (below);
3. creates the `media` row in `processing`;
4. presigns every derivative and stores the resulting URLs in the response and in
   the `media.processed` event;
5. flips the row to `processed`.

**Every failure on the derivative path marks the row `failed`** before returning
— a row stuck in `processing` is a lie about what is in the bucket.

### What the derivatives are

| input | outputs |
| --- | --- |
| image | `thumb` 200 px, `web` 800 px, `hd` 1600 px — WebP, plus the untouched original |
| video | a **poster frame** (stored as `thumb`, WebP, the small size) and one H.264 MP4, scaled to 720p, constant 30 fps, trimmed to 30 s, audio kept (AAC) |

Two asymmetries are deliberate:

- **Videos are not stored as originals.** The 720p/30 s MP4 is the only artifact
  kept, which is where the raw upload's space saving comes from.
- **Images do keep the original**: it is cheap, and it is the source of truth the
  WebP variants were made from.

Keys are derived, never stored as URLs:

```
orig/{id}                        the untouched upload (images only)
proc/{id}/{size}.{ext}           thumb|web|hd → .webp, video → .mp4
```

`orig_key` is left empty for a video, and an empty `listing_id` is normalized to
NULL rather than inserted as an empty string (pgx inserts empty strings as `''`,
not NULL).

### Reading the bytes

`GET /api/v1/media/{id}[/{size}]` is **public** — listing photos are public
marketplace content — and serves:

| `size` | source | content type |
| --- | --- | --- |
| *(empty)* or `web` | `proc/{id}/web.webp` | `image/webp` |
| `thumb`, `hd` | `proc/{id}/{size}.webp` | `image/webp` |
| `video` | `proc/{id}/video.mp4` | `video/mp4` |
| `original` | `orig_key`, images only | detected from the bytes |

An unknown size is `invalid_input`. The response is marked
`immutable` with a one-year `Cache-Control`, which is safe because a media id is
never rewritten. `GET /api/v1/media/{id}/meta` stays behind auth.

A **presigned** URL is a different thing and carries the configured endpoint host
(`minio:9000` inside compose) — valid on the docker network, not from a browser.
That is the same reason the chat UI fetches attachment bytes through the gateway.

### How trust-service reads it

`internal/mediafetch` is trust-service's connection to this layout: it derives the
keys from a media id and tries them in preference order — **the 800 px web WebP**
(smallest analysis-friendly image), then the **poster/thumb** (which is what a
video has instead), then the **full-res original**. The first that exists wins, and
its content type is derived from the key. No variant at all is an error, which the
suggester treats like any other fetch failure: the heuristic answers.

This is also why the image data does not travel in the listing event: the fetcher
in trust-service is the only place that needs the bytes, and it only needs them on
the live suggest path.
