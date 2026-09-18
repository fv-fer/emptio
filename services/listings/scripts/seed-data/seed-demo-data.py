#!/usr/bin/env python3
"""Seed demo data into emptio through the api-gateway.

Creates 10 users, then `--total` listings (default 50) with locally generated
PNG photos: 30% cars (`cars`), 15% living space (`houses` + `apartments`),
the rest spread over other leaf categories.
Attribute values are generated from each category's resolved schema served by
the API itself, so required fields always validate.

**Every seller's address is confirmed first.** Publishing is gated on a confirmed
e-mail, and the gate is a claim inside the access token, so a seeded user has to
do what a person does: read the verification letter and sign in again. The letter
is read from Mailpit (`--mailpit`), because the token exists nowhere else — which
is the point of the flow. A seller who is already confirmed costs one request, so
re-running this is cheap. Without it every `POST /listings` answers 403
"potvrdite e-poštu prije objave oglasa".

Location is always a real `locations` row (a city, or one of its neighbourhoods
40% of the time). On top of that, every listing exercises the pin ladder of
docs/plans/listing-pins.md:

  --street-pct (30%)  a street suggestion: a real street of that location is
                      looked up through GET /api/v1/locations/{id}/streets and
                      its name + point are sent as `street` / `pin_source:
                      "street"` (needs the `streets` table: `make load-streets`)
  --seller-pct (25%)  the seller's own point: 40-900 m from the location
                      centroid, sent as `pin_source: "seller"`
  the rest     (45%)  no pin at all — the API spreads the centroid per listing;
                      half of these still carry a typed `street` name with no
                      coordinates

Usage:
    python3 services/listings/scripts/seed-data/seed-demo-data.py [--gateway URL] [--mailpit URL]
        [--users N] [--total N] [--cars-pct N] [--living-pct N] [--street-pct N]
        [--seller-pct N] [--photos-max N] [--fast] [--dry-run]

Defaults: gateway http://localhost:8080, inbox http://localhost:8025 (Mailpit),
10 users, 50 listings split 30% cars / 15% houses+apartments / 55% other
categories. The gateway rate-limits at 100 req/min burst 10; by default the
script paces itself (~90 req/min) and retries on 429. --fast disables pacing
(expect 429s). A server without the street lookup (404) disables street pins
after one warning instead of failing the run.
"""

import argparse
import hashlib
import io
import json
import math
import random
import re
import struct
import sys
import time
import urllib.error
import urllib.request
import zlib
from urllib.parse import quote

PASSWORD = "demo-password-123"
# Where the confirmation letters are read from: Mailpit, the development inbox
# (`make up` starts it, the web UI is on :8025). A real deployment replaces this
# with whatever holds the mail — see --mailpit.
DEFAULT_MAILPIT = "http://localhost:8025"

FIRST_NAMES = ["Ivan", "Ana", "Marko", "Petra", "Josip", "Marija", "Luka", "Nika", "Filip", "Ema"]
LAST_NAMES = ["Horvat", "Kovačević", "Babić", "Marić", "Jurić", "Novak", "Vuković", "Blažević"]

OTHER_LEAF_CATEGORIES = [
    "phones", "laptops", "bicycles", "sofas", "dogs", "watches",
    "consoles", "lego-building", "coffee-machines", "monitors",
]

CAR_MAKES = ["Škoda", "Volkswagen", "BMW", "Audi", "Mercedes-Benz", "Toyota", "Renault", "Peugeot", "Ford", "Opel"]
CAR_MODELS = {
    "Škoda": ["Octavia", "Fabia", "Superb", "Kodiaq"],
    "Volkswagen": ["Golf", "Passat", "Tiguan", "Polo"],
    "BMW": ["320d", "X5", "520d", "X3"],
    "Audi": ["A4", "Q5", "A6", "A3"],
    "Mercedes-Benz": ["C 220d", "E 200", "GLC", "A 180"],
    "Toyota": ["Corolla", "RAV4", "Yaris", "C-HR"],
    "Renault": ["Clio", "Megane", "Captur"],
    "Peugeot": ["208", "3008", "508"],
    "Ford": ["Focus", "Fiesta", "Kuga"],
    "Opel": ["Astra", "Corsa", "Insignia"],
}
HOUSE_AREAS = ["Vinograd", "Centar", "Maksimir", "Zagvozd", "Rijeka", "Pula", "Varaždin", "Osijek"]
OTHER_BRANDS = {
    "phones": ["Samsung", "Apple", "Xiaomi", "Google"],
    "laptops": ["Lenovo", "HP", "Dell", "Asus", "Apple"],
    "bicycles": ["Giant", "Trek", "Specialized", "Cube"],
    "sofas": ["IKEA", "Jysk", "Möbelmax"],
    "watches": ["Casio", "Seiko", "Fossil", "Tissot"],
    "monitors": ["Dell", "LG", "Samsung", "AOC"],
    "coffee-machines": ["DeLonghi", "Philips", "Krups"],
    "consoles": ["Sony", "Microsoft", "Nintendo"],
    "lego-building": ["LEGO"],
}
DEFAULT_BRANDS = ["Electrolux", "Bosch", "Philips", "Sony"]
GENERIC_ADJECTIVES = ["Premium", "Retro", "Compact", "Pro", "Classic", "Sport"]

PRICE_RANGES_EUR = {
    "cars": (3500, 45000),
    "houses": (90000, 420000),
    "apartments": (50000, 350000),
    "phones": (80, 950),
    "laptops": (250, 2400),
    "bicycles": (120, 2800),
    "sofas": (150, 1900),
    "dogs": (250, 1100),
    "watches": (60, 2600),
    "consoles": (120, 550),
    "lego-building": (25, 300),
    "coffee-machines": (40, 700),
    "monitors": (90, 800),
}
DEFAULT_PRICE = (20, 400)

NUMBER_RANGES = [
    ("year", 1998, 2024), ("mileage_km", 8000, 260000), ("area_m2", 38, 320),
    ("rooms", 1, 7), ("power_hp", 65, 340), ("engine_size_cm3", 999, 2993),
    ("doors_count", 3, 5), ("seats_count", 2, 7), ("storage_gb", 64, 512),
    ("ram_gb", 4, 64), ("screen_size_inch", 6, 75), ("yard_area_m2", 100, 1500),
    ("floors_total", 1, 3), ("year_built", 1965, 2024), ("bathrooms_count", 1, 3),
]

# Street-name fragments used to pull real streets out of a city's OSM lookup
# (GET /api/v1/locations/{id}/streets, see make load-streets). "ulica" alone
# misses cities whose streets are all "Put …" / "Trg …", so the fragments are
# tried in order until one returns rows; the endpoint needs ≥ 2 characters and
# matches unaccented substrings.
STREET_QUERIES = ["ulica", "cesta", "trg", "put", "kralja", "šetalište", "obala", "naselje", "avenija", "sv."]


def make_png(width=800, height=600, seed=b""):
    h = int(hashlib.sha256(seed).hexdigest()[:8], 16)
    r, g, b = (h >> 16) & 255, (h >> 8) & 255, h & 255
    rows = []
    for y in range(height):
        row = bytearray([0])
        for x in range(width):
            band = ((x + y * 3 + (h % 97)) // 64) % 3
            shade = ((x * 7 + y * 13) % 48) - 24
            rr = min(255, max(0, r + shade + (30 if band == 0 else 0)))
            gg = min(255, max(0, g + shade + (30 if band == 1 else 0)))
            bb = min(255, max(0, b + shade + (30 if band == 2 else 0)))
            row += bytes((rr, gg, bb))
        rows.append(bytes(row))
    raw = b"".join(rows)

    def chunk(typ, data):
        c = struct.pack(">I", len(data)) + typ + data
        return c + struct.pack(">I", zlib.crc32(typ + data) & 0xFFFFFFFF)

    ihdr = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr)
            + chunk(b"IDAT", zlib.compress(raw, 6)) + chunk(b"IEND", b""))


class Client:
    def __init__(self, base, fast=False):
        self.base = base.rstrip("/")
        self.fast = fast
        self._last = 0.0

    def _pace(self):
        if self.fast:
            return
        wait = 0.7 - (time.monotonic() - self._last)
        if wait > 0:
            time.sleep(wait)
        self._last = time.monotonic()

    def request(self, method, path, token=None, body=None, raw=None, content_type=None, tries=8):
        url = self.base + path
        for attempt in range(1, tries + 1):
            self._pace()
            data, ct = None, None
            if raw is not None:
                data, ct = raw, content_type
            elif body is not None:
                data, ct = json.dumps(body).encode(), "application/json"
            req = urllib.request.Request(url, data=data, method=method)
            if ct:
                req.add_header("Content-Type", ct)
            if token:
                req.add_header("Authorization", "Bearer " + token)
            try:
                with urllib.request.urlopen(req, timeout=60) as resp:
                    payload = resp.read()
                    return json.loads(payload) if payload else None
            except urllib.error.HTTPError as e:
                err_body = e.read().decode(errors="replace")[:200]
                if e.code == 429 and attempt < tries:
                    delay = float(e.headers.get("Retry-After") or 3) * attempt
                    print(f"    429 rate-limited on {method} {path}, retry in {delay:.0f}s", flush=True)
                    time.sleep(delay)
                    continue
                raise RuntimeError(f"{e.code} on {method} {path}: {err_body}") from None
        raise RuntimeError(f"gave up on {method} {path} after {tries} attempts")


def multipart(filename, content, mime="image/png"):
    boundary = "----emptio" + hashlib.md5(filename.encode()).hexdigest()[:16]
    parts = [
        f"--{boundary}\r\n".encode(),
        f'Content-Disposition: form-data; name="file"; filename="{filename}"\r\n'.encode(),
        f"Content-Type: {mime}\r\n\r\n".encode(),
        content,
        f"\r\n--{boundary}--\r\n".encode(),
    ]
    return b"".join(parts), f"multipart/form-data; boundary={boundary}"


def gen_number(key):
    for prefix, lo, hi in NUMBER_RANGES:
        if prefix in key:
            v = random.randint(lo, hi)
            if "inch" in key:
                return random.choice([v if v <= 8 else random.choice([13, 15, 24, 27, 32, 43, 55, 65])])
            return v
    return random.randint(1, 100)


def gen_attributes(defs, category_id):
    attrs = {}
    for d in defs:
        key = d["key"]
        required = d.get("required", False)
        optional_ok = not required and random.random() < 0.6
        if not required and not optional_ok:
            continue
        if d.get("values"):
            attrs[key] = random.choice(d["values"])
        elif d["type"] == "number":
            attrs[key] = str(gen_number(key))
        elif d["type"] == "boolean":
            attrs[key] = str(random.random() < 0.6).lower()
        elif "brand" in key:
            pool = OTHER_BRANDS.get(category_id, DEFAULT_BRANDS)
            attrs[key] = random.choice(pool)
        elif key == "model":
            attrs[key] = f"{random.choice(GENERIC_ADJECTIVES)} {random.randint(1, 99)}"
        else:
            attrs[key] = f"{random.choice(GENERIC_ADJECTIVES)} {key.replace('_', ' ')}"
    return attrs


def make_title_desc(category_id, attrs):
    brand = attrs.get("brand", "")
    model = attrs.get("model", "")
    area = attrs.get("area_m2", "")
    if category_id == "cars":
        make = random.choice(CAR_MAKES)
        title = f"{make} {random.choice(CAR_MODELS[make])}"
        title += f", {attrs.get('year', '2015')}."
        desc = (f"{make} {model} iz {attrs.get('year')}. godine, {attrs.get('mileage_km')} km,"
                f" {attrs.get('fuel', 'Dizel')}, {attrs.get('gearbox', 'Ručni')} mjenjač.")
    elif category_id == "houses":
        title = f"Kuća {area} m², {random.choice(HOUSE_AREAS)}"
        desc = (f"Samostojeća kuća od {area} m², {attrs.get('rooms')} sobe,"
                f" dvorište {attrs.get('yard_area_m2', '-')} m². {attrs.get('heating', '')}")
    elif category_id == "apartments":
        title = f"Stan {area} m², {random.choice(HOUSE_AREAS)}"
        desc = (f"Stan od {area} m², {attrs.get('rooms')} sobe, kat {attrs.get('floor', '-')},"
                f" {attrs.get('heating', '')}. Odlična lokacija.")
    else:
        name = brand or random.choice(GENERIC_ADJECTIVES)
        title = f"{name} {attrs.get('model', category_id.replace('-', ' '))}".strip()
        desc = f"{title} — dobro očuvano, sve funkcioniše. Kontaktirajte me za detalje."
    return title.strip(), desc.strip()


def offset_latlon(lat, lon, meters, bearing):
    """A point `meters` away from (lat, lon) along `bearing` radians — the same
    equirectangular approximation the map clients use, exact enough under 1 km."""
    dlat = meters * math.cos(bearing) / 111_320
    dlon = meters * math.sin(bearing) / (111_320 * math.cos(math.radians(lat)))
    return lat + dlat, lon + dlon


def load_streets(c, location_id, cache, state):
    """Up to 20 real streets of `location_id` (a city — or a neighbourhood, whose
    lookup is scoped to its parent city), cached per location.

    Returns [] when the server has no street lookup at all: the pin ladder then
    keeps working on its other rungs, and the run says so once instead of dying.
    """
    if location_id in cache:
        return cache[location_id]
    streets = []
    for q in STREET_QUERIES if state["streets"] else []:
        try:
            res = c.request("GET", f"/api/v1/locations/{location_id}/streets?q={quote(q)}&limit=20")
        except RuntimeError as e:
            if "404" not in str(e):
                raise
            state["streets"] = False
            print("  note: this gateway has no street lookup — seeding seller-placed and "
                  "approximate pins only (run `make load-streets` against a rebuilt "
                  "listings service to get street pins)")
            break
        streets = res.get("streets") or []
        if streets:
            break
    cache[location_id] = streets
    return streets


# ── confirming the addresses ────────────────────────────────────────────────
#
# A seeded seller has to be able to publish, and publishing is gated on a
# confirmed address (403 "potvrdite e-poštu prije objave oglasa"). The gate is a
# CLAIM in the access token (`ev`), minted when the token is issued — so there
# are two halves to getting past it, and both are unavoidable:
#
#   1. confirm the address, which means reading the letter that the platform
#      actually sent. The token exists ONLY in that letter, so this reads
#      Mailpit — the development inbox — the way a person reads their inbox;
#   2. sign in AGAIN, because the token from registration was issued before the
#      confirmation and still says `ev: false`. The web app does the same thing
#      (refreshSession() after the verify page); scripts that skip it and hand-
#      edit the database instead end up with a confirmed account and a token
#      that does not know it.


def mailpit_search(mailpit, email):
    """The messages Mailpit holds for one address, newest first."""
    try:
        with urllib.request.urlopen(
                f"{mailpit}/api/v1/search?query={quote('to:' + email)}", timeout=10) as r:
            found = json.load(r).get("messages", [])
    except urllib.error.URLError as e:
        sys.exit(f"cannot read the inbox at {mailpit} ({e.reason}). The confirmation step "
                 f"reads the real letter from there; `make up` starts Mailpit, and "
                 f"--mailpit points this script at another one.")
    return sorted(found, key=lambda m: m.get("Created", ""), reverse=True)


def mailpit_body(mailpit, msg_id):
    with urllib.request.urlopen(f"{mailpit}/api/v1/message/{msg_id}", timeout=10) as r:
        m = json.load(r)
    return (m.get("Text") or "") + (m.get("HTML") or "")


def letter_tokens(mailpit, email, cache):
    """The verify-email tokens this address's letters carry, newest first.

    Newest first matters: issuing a new link retires the previous one, so the
    last letter is the live one and the older ones are there only to be tried and
    refused (they answer one sentence, and the next candidate gets its turn).

    `cache` is message id → tokens, so polling for a letter that has not arrived
    yet costs one request per pass instead of re-reading every letter each time.
    """
    tokens = []
    for m in mailpit_search(mailpit, email):
        mid = m["ID"]
        if mid not in cache:
            cache[mid] = re.findall(r"/verify-email\?token=([A-Za-z0-9_\-]+)", mailpit_body(mailpit, mid))
        for hit in cache[mid]:
            if hit not in tokens:
                tokens.append(hit)
    return tokens


def sign_in(c, email):
    res = c.request("POST", "/api/v1/auth/login", body={"email": email, "password": PASSWORD})
    return res["tokens"]["access_token"]


def ensure_confirmed(c, mailpit, email, token):
    """Confirm `email` and return a token that carries the confirmation.

    Idempotent: a seller who is already confirmed costs one request, which is
    what makes re-running the seeder cheap.
    """
    if c.request("GET", "/api/v1/auth/me", token=token).get("email_verified"):
        return token

    # The letter from registration is usually already waiting. If none of the
    # links it carries works (expired after a day, or spent by an interrupted
    # run), ask for a fresh one and keep looking.
    deadline, tried, cache, polls, asked = time.monotonic() + 30, set(), {}, 0, False
    while time.monotonic() < deadline:
        polls += 1
        for candidate in letter_tokens(mailpit, email, cache):
            if candidate in tried:
                continue
            tried.add(candidate)
            try:
                c.request("POST", "/api/v1/auth/verify-email", body={"token": candidate})
                print(f"  user {email} confirmed the address — the gate is open")
                return sign_in(c, email)
            except RuntimeError as e:
                if "400" not in str(e):
                    raise
        if polls == 10 and not asked:
            # 409 is either "already confirmed" (the check below then returns) or
            # "a link was just sent" — both are fine here, so neither is fatal.
            try:
                c.request("POST", "/api/v1/auth/verify-email/resend", token=token)
            except RuntimeError as e:
                if "409" not in str(e):
                    raise
            asked = True
        if c.request("GET", "/api/v1/auth/me", token=token).get("email_verified"):
            return sign_in(c, email)
        time.sleep(0.5)

    sys.exit(f"could not confirm {email}: no usable verification link in the inbox at "
             f"{mailpit}. Is notification-service running (the letters are sent by it, "
             f"not by auth-service)? `make logs` shows what happened to them.")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--gateway", default="http://localhost:8080")
    ap.add_argument("--mailpit", default=DEFAULT_MAILPIT,
                    help="where the confirmation letters are read from (default %(default)s)")
    ap.add_argument("--users", type=int, default=10)
    ap.add_argument("--total", type=int, default=50)
    ap.add_argument("--cars-pct", type=int, default=30)
    ap.add_argument("--living-pct", type=int, default=15)
    ap.add_argument("--street-pct", type=int, default=30,
                    help="share of listings pinned from a street suggestion (pin_source=street)")
    ap.add_argument("--seller-pct", type=int, default=25,
                    help="share of listings with a seller-placed pin near the centroid")
    ap.add_argument("--photos-max", type=int, default=3)
    ap.add_argument("--fast", action="store_true")
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args()
    if args.street_pct + args.seller_pct > 100:
        sys.exit("--street-pct + --seller-pct must not exceed 100 (the rest stay unpinned)")

    c = Client(args.gateway, fast=args.fast)
    random.seed()

    print(f"gateway: {args.gateway}")

    tree = c.request("GET", "/api/v1/categories")["categories"]
    known = {cat["id"] for cat in tree}
    others_pool = [cid for cid in OTHER_LEAF_CATEGORIES if cid in known]
    if len(others_pool) < 3:
        sys.exit(f"taxonomy lacks expected leaf categories; found: {others_pool}")

    cities = c.request("GET", "/api/v1/locations")["cities"]
    if not cities:
        sys.exit("no locations found — did you run make setup / seed-taxonomy?")
    children_cache = {}
    # id -> (lat, lon) for everything we can point a pin at: cities arrive with
    # the taxonomy payload, neighbourhoods with their parent's children.
    coords = {city["id"]: (city["lat"], city["lon"]) for city in cities}
    street_cache = {}
    state = {"streets": True}
    pin_tally = {"street": 0, "seller": 0, "approx": 0}

    users = []
    for i in range(1, args.users + 1):
        email = f"user{i}@demo.emptio"
        name = f"{FIRST_NAMES[(i - 1) % len(FIRST_NAMES)]} {LAST_NAMES[(i - 1) % len(LAST_NAMES)]}"
        account_type = "business" if i % 4 == 0 else "person"
        try:
            c.request("POST", "/api/v1/auth/register", body={
                "email": email, "password": PASSWORD, "name": name, "account_type": account_type,
            })
            print(f"  user {email} registered ({account_type})")
        except RuntimeError as e:
            if "409" not in str(e):
                raise
            print(f"  user {email} already existed")

        # Sign in rather than reuse the registration response: its token was
        # issued before the address was confirmed, and confirming below has to
        # end in a token that says so (see the note above ensure_confirmed).
        token = ensure_confirmed(c, args.mailpit, email, sign_in(c, email))
        users.append({"email": email, "token": token})

    # Split: --cars-pct% cars, --living-pct% houses + apartments (half/half),
    # the rest across other leaf categories.
    cars_n = round(args.total * args.cars_pct / 100)
    living_n = round(args.total * args.living_pct / 100)
    others_n = max(0, args.total - cars_n - living_n)
    plan = (
        [("cars", cars_n)]
        + [("houses", (living_n + 1) // 2)]
        + [("apartments", living_n // 2)]
        + [(others_pool[i % len(others_pool)], 1) for i in range(others_n)]
    )
    random.shuffle(plan)

    attr_cache, created = {}, {"cars": 0, "houses": 0, "apartments": 0, "other": 0}
    total = sum(n for _, n in plan)
    done = 0
    for category_id, count in plan:
        bucket = category_id if category_id in ("cars", "houses", "apartments") else "other"
        for _ in range(count):
            done += 1
            user = random.choice(users)
            city = random.choice(cities)["id"]
            location_id = city
            if random.random() < 0.4:
                if city not in children_cache:
                    try:
                        nb = c.request("GET", f"/api/v1/locations/{city}/children").get("neighbourhoods", [])
                    except RuntimeError:
                        nb = []
                    children_cache[city] = nb
                    for n in nb:
                        coords[n["id"]] = (n["lat"], n["lon"])
                if children_cache[city]:
                    location_id = random.choice(children_cache[city])["id"]

            if category_id not in attr_cache:
                attr_cache[category_id] = c.request(
                    "GET", f"/api/v1/categories/{category_id}/attributes")["attributes"]
            defs = attr_cache[category_id]
            attrs = gen_attributes(defs, category_id)
            if category_id == "cars":
                attrs.setdefault("brand", random.choice(CAR_MAKES))
            title, desc = make_title_desc(category_id, attrs)

            price_lo, price_hi = PRICE_RANGES_EUR.get(category_id, DEFAULT_PRICE)
            price_cents = random.randrange(price_lo * 100, price_hi * 100, 500)
            condition = "new" if random.random() < 0.15 or category_id in ("lego-building", "phones") else "used"

            # The pin ladder (docs/plans/listing-pins.md): the seller's own point
            # — dragged on the map or accepted from a street suggestion — wins;
            # without one the API spreads the location centroid per listing.
            # `street` is free text and travels on its own too, so an unpinned
            # listing still carries the address line the seller typed.
            body_pin, street = {}, ""
            roll = random.uniform(0, 100)
            wanted = ("street" if roll < args.street_pct
                      else "seller" if roll < args.street_pct + args.seller_pct
                      else "approx")
            streets = []
            if wanted != "approx" or random.random() < 0.5:
                streets = load_streets(c, location_id, street_cache, state)
            if wanted == "street" and streets:
                s = random.choice(streets)
                street = s["name"]
                body_pin = {"pin_lat": s["lat"], "pin_lon": s["lon"], "pin_source": "street"}
                pin_tally["street"] += 1
            elif wanted != "approx":
                # No street suggestions (or none requested): the seller's point.
                lat, lon = coords.get(location_id, (None, None))
                if lat is None:
                    pin_tally["approx"] += 1
                else:
                    plat, plon = offset_latlon(lat, lon, random.uniform(40, 900),
                                               random.uniform(0, 2 * math.pi))
                    body_pin = {"pin_lat": round(plat, 6), "pin_lon": round(plon, 6),
                                "pin_source": "seller"}
                    pin_tally["seller"] += 1
                    if streets and random.random() < 0.5:
                        street = random.choice(streets)["name"]
            else:
                pin_tally["approx"] += 1
                if streets:
                    street = random.choice(streets)["name"]

            image_urls = []
            n_photos = random.randint(1, min(args.photos_max, 3))
            for p in range(n_photos):
                png = make_png(seed=f"{category_id}-{done}-{p}".encode())
                body, ct = multipart(f"{category_id}-{done}-{p}.png", png)
                media = c.request("POST", "/api/v1/media", token=user["token"], raw=body, content_type=ct)
                image_urls.append(f"{args.gateway.rstrip('/')}/api/v1/media/{media['media']['id']}")

            if args.dry_run:
                print(f"[dry-run] ({done}/{total}) {category_id}: {title} | €{price_cents / 100:.0f} | "
                      f"{len(image_urls)} photos | pin={body_pin.get('pin_source', 'spread')}"
                      f"{' | ' + street if street else ''}")
                continue
            listing = c.request("POST", "/api/v1/listings", token=user["token"], body={
                "title": title,
                "description": desc,
                "condition": condition,
                "price_cents": price_cents,
                "category_id": category_id,
                "location_id": location_id,
                # Both optional and omitted when empty: `street` is the free-text
                # address line, body_pin the optional seller/street point.
                **({"street": street} if street else {}),
                "attributes": attrs,
                "image_urls": image_urls,
                **body_pin,
            })
            created[bucket] += 1
            print(f"({done}/{total}) [{user['email']}] {listing['id']}  {title}  "
                  f"€{price_cents / 100:.0f}  {len(image_urls)} photo(s)  "
                  f"{body_pin.get('pin_source', 'spread')}", flush=True)

    print(f"\ndone: {created['cars']} cars, {created['houses']} houses, "
          f"{created['apartments']} apartments, {created['other']} other "
          f"— {args.users} users (password: {PASSWORD})")
    print(f"pins: {pin_tally['street']} street, {pin_tally['seller']} seller, "
          f"{pin_tally['approx']} without a pin (API-spread centroid)")


if __name__ == "__main__":
    main()
