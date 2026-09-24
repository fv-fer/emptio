# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); the versioning rules
for the HTTP API are at the bottom of this file.

Entries are written for **users of the platform and of the API**, not for the
people who changed the code: an internal refactor that changes no behaviour does
not get an entry, and a change to a response shape always does. They are
assembled from PR titles, which is one more reason the titles are written the way
`CONTRIBUTING.md` asks.

## Unreleased

### Added

- **Saving a listing and reserving one.** A heart on every card and listing page,
  a saved page in the account, and a reservation a buyer asks for and the seller
  answers. The heart count is public (it is the listing's own standing); who
  saved a listing is not.
- **Saved searches and their alerts.** "Remind me" on the search page, a list of
  them in the account, and one letter when something new matches — with the two
  windows kept apart: what counts as new, and how often a letter may go out.
- **Notifications as a service.** Every letter, push and SMS is rendered from a
  file and delivered by notification-service, with a delivery log, preferences,
  quiet hours and one-click unsubscribe. Transactional mail (verification,
  password reset) has no switch and no quiet hours; everything else does.
- **Verified sales.** A seller marks a listing sold and may name the buyer from
  their own conversations; that buyer confirms in the chat, and the seller earns
  one verified sale per distinct buyer.
- **Reporting.** Report a listing from its page; moderators read the reports.
- **Maps and pins.** Self-hosted vector tiles, a browse map, a pin on the listing
  page, and a sell flow that lets the seller place the exact point — or, if they
  do not, a deterministic spread so listings sharing a location do not stack.
- **Phone verification, as an optional channel.** The code, its single live
  secret per account, its slow hash and its attempt limit; the SMS itself is
  optional infrastructure like the mail server.
- **Category suggestion from a photo**, answered by an optional local model on a
  second machine; with the model off, the title heuristic answers instead.

### Changed

- **The schema is a migration series.** Each service owns
  `migrations/0001_init.sql` (the schema written once, rather than a diff log of
  `ALTER` statements), applied by `make migrate` before any service starts. This
  is internal: no table or column changed meaning.
- **The letters leave from one service.** auth-service no longer talks SMTP; it
  asks notification-service for a letter with a token, and the copy lives in
  files rather than in Go.
- **Kafka publishes flush in 25 ms** rather than kafka-go's default second, which
  is what made a freshly published listing appear on the board immediately.

### Fixed

- An expired listing is gone from the board at its deadline **even with every
  worker down**: visibility is a stored deadline compared where it is read, and
  the sweeper only makes the stored status agree.
- A seller can mark a *reserved* listing sold (the guard asked for `active`
  alone, which a held listing is not).
- The unsubscribe link in an alert points at the API, not at the site — the site
  answers that path with its own 404, and only the person clicking it would have
  seen that.
- A newline in an address can no longer inject a mail header, and registration
  refuses an address the standard library cannot parse.

## API versioning

`/api/v1` is a **promise**, and `docs/api/` is what it promises:

- **The OpenAPI specs are the contract**, and a drift test fails the build when a
  gateway route and the spec disagree — so a route nobody documented cannot ship,
  and a documented route cannot quietly disappear.
- **Additive changes only**: a new endpoint, a new optional request field, a new
  response field. A client that ignores what it does not know keeps working.
- **A breaking change means `/api/v2`**, served side by side. Removing a field,
  changing its type, tightening a validation rule that accepted valid input, or
  changing what a status code means are all breaking. There is no deprecation
  window yet, because there are no external clients yet; when there are, the
  window gets written here.
- **Error codes are part of the contract**: the `code` in `{"code","message"}`
  is what clients branch on, and a new code is additive while changing the
  meaning of an existing one is breaking.
