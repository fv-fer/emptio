/**
 * @emptio/i18n — every user-facing string in the emptio frontends (web + mobile),
 * as named constants. This is the single file where UI copy lives.
 *
 * Values are Croatian; brand names, API paths and the example email stay as-is.
 */

// ── brand & metadata ─────────────────────────────────────────────────────────
//
// The PRODUCT's name lives here and nowhere else: every user-facing string that
// needs it is built from BRAND_NAME, and nothing else in the repository is
// renamed after it. The PROJECT is `emptio` — repo, Go module paths, @emptio/*
// packages, Docker images, database and topic names all stay as they are (see
// AGENTS.md and docs/plans/reporting-unread-email-and-brand.md §5.2).
//
// The name is still the project's: the branding work is waiting on the owner's
// choice, and this is the one line that changes when it lands.
export const BRAND_NAME = "emptio";
export const BRAND_TAGLINE = "kupujte i prodajte u blizini";
export const META_TITLE = `${BRAND_NAME} · ${BRAND_TAGLINE}`;
export const META_DESCRIPTION =
  "Tržnica oglasâ — kontaktirajte prodavatelje izravno, bez online plaćanja.";
export const HTML_LANG = "hr";
/** Displayed currency prefix (Croatia uses EUR). */
export const CURRENCY_SYMBOL = "€";

// ── shared actions & placeholders ────────────────────────────────────────────
export const SIGN_IN = "Prijava";
export const SIGN_OUT = "Odjava";
export const SEARCH_PLACEHOLDER = "Pretraži oglase…";
export const SEARCH_ARIA_LABEL = "Pretraži oglase";
export const EMAIL_PLACEHOLDER = "you@example.com";
export const PASSWORD_PLACEHOLDER = "Lozinka";
export const SAMPLE_PHOTO = "primjer fotografije";
export const PHOTO_PLACEHOLDER = "fotografija";
export const NO_PHOTO_YET = "još nema fotografije";

// ── top navigation ───────────────────────────────────────────────────────────
export const NAV_MESSAGES = "Poruke";
export const NAV_SELL = "Prodaj";
export const NAV_ACCOUNT_ARIA_LABEL = "Račun";
/** The saved listings' entry in the top nav. It sits BETWEEN "Prodaj" and the
 *  avatar, as the same kind of button: the saved page is a place a person goes
 *  back to on purpose, not a corner of the account page. */
export const NAV_SAVED = "Sačuvani";

// ── footer ───────────────────────────────────────────────────────────────────
/** Built from BRAND_NAME rather than spelled out: a hardcoded "© emptio" would
 *  quietly survive the rename and end up as the one place the old name lives. */
export const FOOTER_NOTICE = `© ${BRAND_NAME} · bez plaćanja u aplikaciji · sigurno se nađite · `;
export const FOOTER_SIGN_IN_LINK = "prijavite se";

// ── home ─────────────────────────────────────────────────────────────────────
export const HOME_HERO_LEAD = "Kupujte i prodajte";
export const HOME_HERO_ACCENT = "u blizini";
export const HOME_SUBTITLE =
  "Pošaljite poruku prodavatelju, nađite se i platite osobno. Bez blagajne, bez naknada.";
export const HOME_SEARCH_BUTTON = "Traži";
export const HOME_CATEGORIES_HEADING = "Kategorije";
export const RECOMMENDED_HEADING = "Preporučeno";
export const POOL_LABEL = "skup · ";
/** Human-readable names for the backend recommendation pools. */
export const POOL_LABELS: Record<string, string> = {
  personalized: "personalizirano",
  attrs: "po atributima",
  trending: "u trendu",
  empty: "prazno",
};
export const RECOMMENDATIONS_EMPTY =
  "Ovdje još nema ničega — poslužuje li gateway preporuke na :8080?";

// ── search page ──────────────────────────────────────────────────────────────
export const RESULTS_HEADING = "Rezultati";
export const RESULTS_FOR_PREFIX = " za „";
export const RESULTS_QUOTE_END = "”";
export const RESULTS_FOUND_SUFFIX = " pronađeno";
export const NO_MATCHES = "Nema pogodaka — probajte s manje riječi.";
export const VIEW_TOGGLE_GRID = "Prikaz mreže";
export const VIEW_TOGGLE_LIST = "Prikaz liste";
export const SORT_LABEL = "Sortiraj";
/** ?sort= values — keep in sync with services/search-service handler. */
export const SORT_OPTIONS = [
  { value: "views_desc", label: "Najviše pregleda" },
  { value: "price_asc", label: "Cijena: niža prvo" },
  { value: "price_desc", label: "Cijena: viša prvo" },
  { value: "date_desc", label: "Datum objave: noviji prvo" },
  { value: "date_asc", label: "Datum objave: stariji prvo" },
] as const;
export const VIEWS_COUNT = "pregleda";
export const VIEWS_COUNT_ONE = "pregled";

// ── search filters sidebar ───────────────────────────────────────────────────
export const FILTERS_HEADING = "Filtri";
export const FILTERS_PRICE_LABEL = "Cijena (€)";
export const FILTERS_FROM = "od";
export const FILTERS_TO = "do";
export const FILTERS_CLEAR = "Očisti filtre";
export const FILTERS_YES = "Da";
export const FILTERS_NO = "Ne";
export const FILTERS_ANY_OPTION = "Svi";
export const PREVIOUS_PAGE = "← Prethodna";
export const NEXT_PAGE = "Sljedeća stranica →";

// ── auth ─────────────────────────────────────────────────────────────────────
export const AUTH_LOGIN_TITLE_LEAD = "Dobro došli";
export const AUTH_LOGIN_TITLE_ACCENT = "natrag";
export const AUTH_REGISTER_TITLE_LEAD = "Pridružite se";
export const AUTH_REGISTER_TITLE_ACCENT = "tržnici";
export const REGISTER_TAB = "Registracija";
export const CREATE_ACCOUNT_BUTTON = "Izradi račun";
export const DISPLAY_NAME_PLACEHOLDER = "Ime za prikaz";
export const MIN_PASSWORD_PLACEHOLDER = "Najmanje 8 znakova";
export const SOMETHING_WENT_WRONG = "Nešto je pošlo po zlu.";
export const SIGNED_IN_AS_PREFIX = "Prijavljeni ste kao ";
export const CONTINUE_BROWSING = "Nastavi pregledavati";
export const PERSON_ACCOUNT_LABEL = "Osobno";
export const BUSINESS_ACCOUNT_LABEL = "Poslovno";
export const ACCOUNT_TYPE_LABELS: Record<"person" | "business", string> = {
  person: PERSON_ACCOUNT_LABEL,
  business: BUSINESS_ACCOUNT_LABEL,
};
/** Dev-facing debug line under the form: `POST /api/v1/auth/{mode}` — API notation stays untranslated. */
export const AUTH_DEBUG_ENDPOINT_PREFIX = "POST /api/v1/auth/";
export const AUTH_DEBUG_REGISTER_RESULT = " · 201 {user, tokens}";
export const ACCOUNT_TYPE_PREFIX = "vrsta računa · ";

// ── account ──────────────────────────────────────────────────────────────────
export const NOT_SIGNED_IN_ON_DEVICE = "Niste prijavljeni na ovom uređaju.";
export const LOADING_PROFILE = "Učitavanje profila…";
export const SIGN_IN_FAILED = "Prijava nije uspjela";

// ── messages / chats ─────────────────────────────────────────────────────────
export const NO_CONVERSATIONS_YET = "Još nema razgovora.";
export const LISTING_CHAT = "Razgovor o oglasu";
export const CONVERSATION = "Razgovor";
export const PICK_CONVERSATION_HINT = "Odaberite razgovor za prikaz poruka.";
export const WRITE_MESSAGE_PLACEHOLDER = "Napišite poruku…";

// ── sell flow (web wizard + mobile scaffold) ─────────────────────────────────
export const SELL_STEPS = ["Osnovno", "Kategorija", "Detalji", "Lokacija", "Pregled"] as const;
export const WHAT_ARE_YOU_SELLING_PLACEHOLDER = "Što prodajete?";
export const RETRY_UPLOAD_LINK = "ponovi učitavanje";
export const SELECT_PLACEHOLDER = "Odaberite…";
export const CITY_LABEL = "Grad";
export const SELECT_CITY_PLACEHOLDER = "Odaberite grad…";
export const NEIGHBOURHOOD_LABEL = "Kvart";
export const NEIGHBOURHOOD_OPTIONAL = "Neobavezno";
export const PRICE_LABEL = "Cijena · €";
export const PRICE_EXAMPLE_PLACEHOLDER = "340";
export const PRICE_IN_EUR_PLACEHOLDER = "Cijena u €";
export const CONDITION_NEW_LABEL = "Novo";
export const CONDITION_USED_LABEL = "Korišteno";
/** Keys are the raw condition values persisted to the listings API. */
export const CONDITION_LABELS: Record<string, string> = {
  "new": CONDITION_NEW_LABEL,
  "used": CONDITION_USED_LABEL,
};
export const REVIEW_TITLE_LABEL = "Naslov:";
export const REVIEW_CATEGORY_LABEL = "Kategorija:";
export const REVIEW_PRICE_LABEL = "Cijena:";
export const REVIEW_PHOTOS_READY_LABEL = "Spremne fotografije:";
export const REVIEW_STREET_LABEL = "Ulica:";
export const YOUR_AD_IS_LIVE = "Vaš oglas je objavljen";
export const VIEW_LISTING = "Pogledaj oglas";
export const PUBLISH_ANOTHER = "Objavi još jedan oglas";
export const BACK_BUTTON = "Natrag";
export const CONTINUE_BUTTON = "Nastavi";
export const PUBLISHING_STATUS = "Objavljivanje…";
export const PUBLISH_AD_BUTTON = "Objavi oglas";
export const POST_AN_AD_TITLE = "Postavi oglas";
export const AD_PUBLISHED_ALERT = "Oglas je objavljen";
export const PUBLISH_FAILED_ALERT = "Objava nije uspjela";
export const UNKNOWN_ERROR_FALLBACK = "nepoznata greška";
export const MEDIA_PIPELINE_NOTE =
  "Ovdje slijedi učitavanje fotografija · media pipeline je već spojen u @emptio/api.";

// ── listing detail ───────────────────────────────────────────────────────────
export const MESSAGE_SELLER_BUTTON = "Pošalji poruku prodavatelju";
export const OPENING_STATUS = "Otvaranje…";
export const MESSAGE_SIGN_IN_FIRST = "Niste prijavljeni · prijavite se za slanje poruka";
export const GALLERY_PREV = "Prethodna fotografija";
export const GALLERY_NEXT = "Sljedeća fotografija";
export const GALLERY_THUMBS_ARIA = "Fotografije oglasa";
export const GALLERY_IMAGE_N = (n: number) => "Fotografija " + n;
export const SAFETY_NOTE = "Bez plaćanja unutar aplikacije · dogovorite siguran susret na javnom mjestu.";

// ── mobile tabs ──────────────────────────────────────────────────────────────
export const TAB_HOME = "Početna";
export const TAB_SEARCH = "Traži";
export const TAB_SELL = NAV_SELL;
export const TAB_CHATS = "Razgovori";
export const TAB_ACCOUNT = "Račun";

// ── mobile search ────────────────────────────────────────────────────────────
export const SEARCH_EMPTY_HINT = "Upišite pojam za pretragu — rezultati dolaze s GET /search.";

// ── mobile feed ──────────────────────────────────────────────────────────────
export const WELCOME_BACK_TITLE = "Dobro došli natrag.";

// ── home hero ─────────────────────────────────────────────────────────────────
export const HOME_EYEBROW = "besplatno objavljivanje · bez naknada";
export const HOME_HERO_PLACEHOLDER = "Bicikl, kauč, iPhone…";
export const HOME_ALL_CATEGORIES = "Sve kategorije";
export const HOME_ALL_LOCATIONS = "Sve lokacije";
export const HOME_POPULAR_LABEL = "Popularno:";
export const HOME_POPULAR_TERMS = ["bicikl", "iphone", "kauč", "televizor", "auto"] as const;

// ── home search widget ────────────────────────────────────────────────────────
export const HOME_BACK = "Natrag";
export const HOME_SELECT_ALL_IN = (name: string) => "Svi oglasi u " + name;
export const HOME_SUBCATS_OF = (name: string) => "Potkategorije " + name;
export const HOME_KM = "km";
export const HOME_RADIUS_LABEL = "Radijus oko lokacije";
export const HOME_RADIUS_SHORT = "Radijus";
export const HOME_RADIUS_HINT = "odaberite lokaciju za radijus";
export const HOME_SEARCH_FILTER_CITY = "Pretraži lokacije…";
export const HOME_SEARCH_FILTER_NONE = "Nema rezultata";
export const HOME_ATTRS_HEADING = "Parametri kategorije";
export const HOME_ATTRS_NONE = "Ova kategorija nema dodatnih parametara";
export const HOME_ATTRS_SUBCAT_HINT = "Odaberite potkategoriju za preciznije parametre";
export const HOME_ATTRS_COUNT = (n: number) => (n === 1 ? "1 parametar" : n + " parametara");
export const HOME_ATTRS_ADD = "Dodaj atribut";
export const HOME_ATTRS_ADD_POOL = "Dodatni boolean atributi — dodaju se s vrijednošću Da";
export const HOME_DEFAULTS_HEADING = "Zadani parametri";
export const HOME_SEARCH_SUBMIT = "Pretraži";
export const HOME_SEARCH_MAPS_TO = "mapira na GET /api/v1/search";

// ── search page ───────────────────────────────────────────────────────────────
export const FILTERS_CATEGORY_LABEL = "Kategorija";
export const FILTERS_CONDITION_LABEL = "Stanje";
export const FILTERS_LOCATION_LABEL = "Lokacija";
/** Shown when a location filter is applied but its name cannot be resolved
 *  (e.g. a neighbourhood restored from a URL without its city). */
export const LOCATION_SELECTED_FALLBACK = "Odabrana lokacija";
export const FILTERS_RADIUS_LABEL = "Radijus ·";
export const FILTERS_KM_SUFFIX = " km od vas";
export const FILTERS_MAPS_TO = "mapira na";
export const FILTERS_REMOVE_ARIA = "Ukloni filtar";
export const FILTERS_CLOSE_ARIA = "Zatvori filtre";

// ── listing detail ────────────────────────────────────────────────────────────
export const BREADCRUMB_HOME = "Početna";
export const LISTING_POSTED_META = "objavljeno";
export const DESCRIPTION_HEADING = "Opis";
export const DETAILS_HEADING = "Detalji";
export const PICKUP_LOCATION_HEADING = "Lokacija preuzimanja";
export const SOLD_BADGE = "Prodano";
export const SELLER_LABEL = "Prodavatelj";
export const MESSAGE_SELLER_OPTIONS = [
  "Je li oglas još dostupan?",
  "Mogu li doći pogledati?",
  "Možete li poslati više fotografija?",
] as const;
export const MESSAGE_CUSTOM_PLACEHOLDER = "Napišite poruku…";
export const MESSAGE_OPEN_CONVERSATION = "Otvori razgovor";
export const MSG_RETRY = "Pokušaj ponovno";
export const MSG_SEND_FAILED = "Nije poslano";

// ── sell wizard ───────────────────────────────────────────────────────────────
export const SELL_TITLE_LABEL = WHAT_ARE_YOU_SELLING_PLACEHOLDER;
export const SELL_TITLE_PLACEHOLDER = "npr. Bicikl, okvir M";
export const SELL_TITLE_HINT = "Jasan naslov prodaje brže.";
export const SELL_TITLE_ERROR = "Najmanje 5 znakova: marka, model, veličina.";
export const SELL_PHOTOS_LABEL = "Fotografije";
export const SELL_PHOTOS_HINT = "POST /media · WebP inačice automatski · do 10 datoteka";
export const SELL_DROPZONE_TITLE = "Dodirnite za dodavanje fotografija";
export const SELL_DROPZONE_SUB = "ili ih povucite ovdje";
export const SELL_COVER_CHIP = "naslovna";
export const SELL_PHOTO_COUNT_PREFIX = "fotografija: ";
export const SELL_PHOTOS_REORDER_HINT = "Povucite fotografije za promjenu redoslijeda — prva slika je naslovna.";
export const SELL_PICK_CATEGORY_TITLE = "Odaberite kategoriju";
export const SELL_PICK_CATEGORY_HINT = "Uđite u kategoriju i birajte do najdublje razine · GET /categories";
export const SELL_CATEGORY_CHANGE = "Promijeni kategoriju";

// Pin picker (docs/plans/listing-pins.md): the seller can place an exact point
// on the map at any moment, and the location stays approximate until they do.
export const SELL_PIN_LABEL = "Točna lokacija na karti";
export const SELL_PIN_HINT = "Povucite iglu ili kliknite bilo gdje na karti.";
export const SELL_PIN_STATE_APPROX = "Približna lokacija";
export const SELL_PIN_STATE_APPROX_HINT = "Oglas se prikazuje u približnom području dok ne postavite iglu.";
export const SELL_PIN_STATE_EXACT = "Točna lokacija";
export const SELL_PIN_STATE_EXACT_HINT = "Kupci će vidjeti upravo ovu točku.";
export const SELL_PIN_RESET = "Vrati na predloženu lokaciju";
export const SELL_PIN_OUTSIDE_AREA = "Iglu ste postavili izvan približnog područja odabrane lokacije.";
export const SELL_PIN_ARIA = "Karta za odabir točne lokacije oglasa";

// Street autocomplete (P2): the field stays free text — suggestions come from
// the OpenStreetMap street table of the chosen city, and typing something the
// table does not know is always allowed.
export const SELL_STREET_SUGGEST_ARIA = "Predložene ulice";
export const SELL_STREET_SUGGEST_HINT = "Odaberite ulicu s popisa ili upišite svoju.";
export const SELL_STREET_NO_MATCH = "Nema predložene ulice — upišite naziv i povucite iglu na kartu.";

// Attribute section titles — big category schemas (>12 fields) are grouped
// by topic in the sell details step instead of one flat list.
export const SELL_ATTR_GROUP_BASIC = "Osnovno";
export const SELL_ATTR_GROUP_ENGINE = "Motor i pogon";
export const SELL_ATTR_GROUP_TYPE = "Tip i dimenzije";
export const SELL_ATTR_GROUP_EXTERIOR = "Vanjski izgled";
export const SELL_ATTR_GROUP_EQUIPMENT = "Oprema i pogodnosti";
export const SELL_ATTR_GROUP_SAFETY = "Sigurnost";
export const SELL_ATTR_GROUP_TECH = "Multimedija i povezivanje";
export const SELL_ATTR_GROUP_HISTORY = "Stanje i povijest";
export const SELL_ATTR_GROUP_OTHER = "Ostalo";
export const SELL_ITEM_DETAILS_TITLE = "Detalji artikla";
export const SELL_ITEM_DETAILS_HINT = "Polja se prilagođavaju kategoriji · GET /categories/{id}/attributes";
/** Legend under the details-step header: the yellow asterisk marks required
 *  fields; optional fields carry no marker at all. */
export const SELL_REQUIRED_LEGEND = "obavezno polje";

// manufacturer → model catalog cascade in the sell wizard (vehicles add an
// engine step). Picking auto-fills the attribute fields below; every value
// stays editable afterwards.
export const VEHICLE_PICKER_HINT = "Proizvođač → Model · odabir automatski popunjava polja ispod (kasnije ih možete mijenjati).";
export const MANUFACTURER_LABEL = "Proizvođač";
export const VEHICLE_MODEL_LABEL = "Model";
export const VEHICLE_ENGINE_LABEL = "Motor";
/** Trailing "Ostalo" entry in the manufacturer/model selects: choosing it in
 *  the manufacturer list turns the Model field into free text (the make is
 *  not in the catalog); choosing it as the model keeps the pick as-is. */
export const VEHICLE_OTHER_LABEL = "Ostalo";
export const VEHICLE_MODEL_FREE_PLACEHOLDER = "npr. model koji nije na popisu";
export const SELL_ATTR_EMPTY_TITLE = "Ovdje nije potrebno ništa dodatno.";
export const SELL_ATTR_EMPTY_HINT = "Ova kategorija nema polja atributa, nastavite dalje.";
export const SELL_DESC_LABEL = "Opis";
export const SELL_DESC_PLACEHOLDER = "Stanje, starost, mane, što je uključeno…";
export const SELL_LOCATION_TITLE = "Gdje se artikal nalazi?";
export const SELL_LOCATION_HINT = "Županija i grad — isto kao na pretrazi.";
export const SELL_COUNTY_LABEL = "Županija";
export const SELL_COUNTY_PLACEHOLDER = "Odaberite županiju…";
export const SELL_REVIEW_TITLE = "Pregled";
export const SELL_REVIEW_HINT = "Ovako će oglas izgledati nakon objave.";
export const SELL_GATE_TITLE = "Napišite naslov od najmanje 5 znakova i dodajte barem jednu fotografiju.";
export const SELL_GATE_CATEGORY = "Odaberite kategoriju do posljednje razine.";
export const SELL_GATE_DETAILS = "Ispunite obavezna polja kategorije.";
export const SELL_GATE_LOCATION = "Odaberite županiju i grad te unesite cijenu.";

// ── account ───────────────────────────────────────────────────────────────────
export const ACCOUNT_HEADING = "Račun";
export const ACCOUNT_TYPE_ROW = "Vrsta računa";
export const ACCOUNT_SIGN_IN_ROW = "Prijava";
export const ACCOUNT_SIGN_IN_EMAIL_ONLY = "E-pošta";
export const ACCOUNT_MEMBER_SINCE = "Član od";
export const EDIT_PROFILE = "Uredi profil";
export const MY_ADS_HEADING = "Moji oglasi";
export const MY_ADS_BLOCKED_ON_BACKEND = "blokirano na backendu";
export const MY_ADS_BLOCKED_TITLE = "Ploči prodavatelja nedostaje jedan endpoint";
export const MY_ADS_BLOCKED_BODY =
  "Gateway nema način za dohvat vlastitih oglasa: GET /listings filtrira samo po lokaciji i kategoriji. Dodavanje JWT parametra seller_id=me otključava ovaj zaslon: upravljanje oglasima, oznaka prodano ili arhivirano (PATCH /listings/{id}/status već postoji).";
export const MY_ADS_BLOCKED_TODO = "praćeno kao TODO(open-gap1) u emptio-marketplace-plan.md";
export const RECENTLY_VIEWED_HEADING = "Nedavno pregledano";
export const VIEWED_EMPTY = "Još niste pregledali nijedan oglas.";

// Account page "Moji oglasi" (owner-only view counters) + state chips.
export const STATUS_ACTIVE = "Aktivan";
export const MY_ADS_EMPTY = "Još nemate objavljenih oglasa.";
export const MY_ADS_EMPTY_CTA = "Objavi prvi oglas";

// ── auth ──────────────────────────────────────────────────────────────────────
export const AUTH_EYEBROW = ACCOUNT_HEADING;
export const AUTH_LOGIN_LEAD = "Prijavite se za slanje poruka prodavateljima i objavu vlastitih oglasa.";
export const AUTH_REGISTER_LEAD = "Stvorite račun za slanje poruka prodavateljima i objavu oglasa.";
export const AUTH_EMAIL_LABEL = "E-pošta";
export const AUTH_PASSWORD_LABEL = PASSWORD_PLACEHOLDER;
export const AUTH_DISPLAY_NAME_LABEL = "Ime za prikaz";
export const AUTH_EMAIL_ERROR = "Unesite ispravnu adresu e-pošte.";
export const AUTH_PASSWORD_ERROR = "Unesite lozinku.";
export const AUTH_NAME_ERROR = "Ime za prikaz je obavezno.";
export const AUTH_OR = "ili";
export const AUTH_GOOGLE = "Nastavi s Googleom";
export const AUTH_GOOGLE_UNAVAILABLE = "Google prijava nije konfigurirana u ovoj instalaciji. Registrirajte se e-poštom.";
export const AUTH_SHOW_PASSWORD = "Prikaži lozinku";
export const AUTH_BAD_CREDENTIALS = "Podaci se ne podudaraju s računom.";

// ── messages ──────────────────────────────────────────────────────────────────
export const MSG_HEADING = NAV_MESSAGES;
export const MSG_WS_LIVE = "ws uživo";
export const MSG_ALL_CHATS = "Svi razgovori";
export const MSG_TYPICALLY_REPLIES = "obično odgovara u roku od sat vremena";
export const MSG_BACK_ARIA = "Natrag na razgovore";
export const MSG_ATTACH_ARIA = "Dodaj fotografiju";
export const MSG_SEND_ARIA = "Pošalji poruku";
export const MSG_TODAY = "Danas";
export const MSG_YESTERDAY = "Jučer";

// ── maps (detail area circles + /map browsing surface) ───────────────────────
/** Swap-link labels between the results list and the map view. */
export const MAP_VIEW = "Karta";
export const LIST_VIEW = "Lista";
/** /map floating toolbar. */
export const MAP_FILTERS_BUTTON = "Filteri";
export const MAP_LOADING = "Učitavanje oglasa za kartu…";
export const MAP_ERROR = "Karta se nije uspjela učitati — pokušajte ponovno.";
export const MAP_EMPTY = "Na karti nema oglasa za trenutne filtre.";
export const MAP_EMPTY_LIST_CTA = "Pogledaj rezultate kao listu";
/** Shown when more matches exist than the map displays (fetch cap ~1000). */
export const MAP_CAP_NOTE = (total: number) =>
  `Karta prikazuje prvih ${total} oglasa — suzite pretragu za cijeli popis.`;
/** Hover card on the map opens the listing (clicking a pin goes straight
 *  there; the card is the browser's preview of that click). */
export const MAP_OPEN_LISTING = "Otvori oglas";
export const MAP_ARIA_LABEL = "Karta oglasa";
/** Visible map credit (tiles © OpenMapTiles / data © OpenStreetMap, ODbL).
 *  The web renders it through MapLibre's AttributionControl; the native map
 *  has no equivalent for a self-hosted style that carries no `attribution`
 *  field (embedding one there would double the credit in the browser), so
 *  the mobile screens draw this line themselves. */
export const MAP_ATTRIBUTION = "© OpenMapTiles © OpenStreetMap contributors";
/** Marker/tile status fallback when a hit lacks coordinates. */
export const MAP_NO_COORDS = "Oglas bez lokacije na karti";
/** Detail-page map: the circle is approximate, not the exact address. */
export const MAP_APPROX_NOTE = "približno područje";
/** ...unless the seller placed the point themselves ("seller") or it resolved
 *  to a street ("street") — then the pin IS the location and no area circle is
 *  drawn around it (docs/plans/listing-pins.md). */
export const MAP_PIN_EXACT_NOTE = "točna lokacija";
export const MAP_PIN_STREET_NOTE = "ulica, približno";
export const MAP_AREA_CAPTION = (name: string) => `${name} (${MAP_APPROX_NOTE})`;
export const MAP_AREA_CAPTION_WITH_STREET = (street: string, name: string) =>
  `${street} · ${name} (${MAP_APPROX_NOTE})`;
export const MAP_SEARCH_IN_AREA = "Pretraži u ovom području";
export const MAP_DETAIL_ARIA = "Karta lokacije oglasa";
/** Listings whose location row has no coordinates (should not happen with
 *  the seeded taxonomy, but render gracefully if it does). */
export const MAP_LOCATION_UNAVAILABLE = "Lokacija nije dostupna na karti.";
/** Optional seller-entered street line on the sell location step. */
export const STREET_LABEL = "Ulica (neobavezno)";
export const STREET_PLACEHOLDER = "npr. Ulica grada 12";

// ── listing lifecycle (states, countdowns, the seller's actions) ────────────
// Six states, and the two hidden ones are NOT the same thing: `paused` is the
// seller's holiday and comes back by itself, `suspended` is a moderator's
// review and comes back only when somebody decides. `archived` is gone — the
// server renamed it to `removed` because it used to mean both of those at once.
export const STATE_ACTIVE = "Aktivan";
export const STATE_SOLD = "Prodano";
export const STATE_EXPIRED = "Istekao";
export const STATE_PAUSED = "Pauzirano";
export const STATE_SUSPENDED = "Na pregledu";
export const STATE_REMOVED = "Uklonjeno";

/** Croatian day plural: 1/21/31 → "dan", everything else → "dana"
 *  (11–14 included: "11 dana"). */
export function dayWord(days: number): string {
  const mod100 = days % 100;
  if (mod100 >= 11 && mod100 <= 14) return "dana";
  return days % 10 === 1 ? "dan" : "dana";
}
/** "30 dana" — for a duration option. */
export function daysLabel(days: number): string {
  return `${days} ${dayWord(days)}`;
}
/** "još 12 dana" — the countdown under a listing title. */
export function daysLeftLabel(days: number): string {
  return `još ${days} ${dayWord(days)}`;
}

export const DAYS_LEFT_PREFIX = "još";
export const NEVER_EXPIRES = "Neograničeno";
export const EXPIRES_TODAY = "istječe danas";
export const EXPIRED_ON = "istekao";
export const SOLD_ON = "Prodano";
export const SOLD_GRACE_HINT = "u oglasniku još 24 h";
export const PAUSED_UNTIL = "pauza do";

// ── dates ────────────────────────────────────────────────────────────────────
// One format per purpose, in one place. Dates used to be formatted ad hoc at
// each call site, which is how a page ends up mixing "13. 9. 2026." with
// "13. rujna" and, once, printing a listing id where a date belonged.
const DATE_LOCALE = "hr-HR";
const DATE_FULL: Intl.DateTimeFormatOptions = { day: "numeric", month: "long", year: "numeric" };
const DATE_SHORT: Intl.DateTimeFormatOptions = { day: "numeric", month: "long" };

/** "13. rujna 2026." — a date that stands alone (a published ad, a chat day). */
export function formatDate(iso?: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleDateString(DATE_LOCALE, DATE_FULL);
}
/** "13. rujna" — inside a row whose year is implied ("Prodano 13. rujna"). */
export function formatDateShort(iso?: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleDateString(DATE_LOCALE, DATE_SHORT);
}
/** "16:53" — the timestamp on a chat bubble. */
export function formatTime(iso?: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleTimeString(DATE_LOCALE, { hour: "2-digit", minute: "2-digit" });
}
export const SUSPENDED_SINCE = "na pregledu od";
export const SUSPENDED_REASON = "Razlog";
export const REMOVED_ON = "Uklonjeno";
export const RENEW_LISTING = "Objavi ponovno";
export const RESUME_LISTING = "Vrati oglas";
export const REMOVE_LISTING = "Ukloni";
export const MARK_SOLD = "Označi prodano";
export const PAUSE_LISTING = "Pauza";
export const PAUSE_1D = "1 dan";
export const PAUSE_3D = "3 dana";
export const PAUSE_7D = "7 dana";
export const PAUSE_HINT = "oglas se skriva i sam se vraća; trajanje se produljuje za vrijeme pauze";
export const STATE_FILTER_ALL = "Svi";
export const CONFIRM_REMOVE = "Ukloniti oglas? Ova se radnja ne može poništiti.";
export const ACTION_FAILED = "Radnja nije uspjela. Pokušajte ponovno.";
export const OWN_LISTING_BAR = "Ovo je vaš oglas";
export const OWN_LISTING_EDIT = "Uredi";

// ── duration tiers (sell page + "Objavi ponovno") ───────────────────────────
export const DURATION_HEADING = "Trajanje oglasa";
export const DURATION_LABEL_30 = "30 dana";
export const DURATION_LABEL_60 = "60 dana";
export const DURATION_LABEL_90 = "90 dana";
export const DURATION_LABEL_UNLIMITED = "Neograničeno";
export const DURATION_FREE = "Besplatno";
export const DURATION_COMING_SOON = "Naplata trajanja dolazi kasnije; do tada su sva trajanja besplatna.";
export const DURATION_PICK = "Odaberite trajanje";
/** The duration row in the sell page's review summary. */
export const REVIEW_DURATION_LABEL = "Trajanje";

// ── quick edit (price + description only) ───────────────────────────────────
export const EDIT_LISTING = "Uredi oglas";
export const EDIT_PRICE_LABEL = "Cijena (EUR)";
export const EDIT_DESCRIPTION_LABEL = "Opis";
export const EDIT_SAVE = "Spremi";
export const EDIT_CANCEL = "Odustani";
export const EDIT_LOCKED_HINT =
  "Nakon objave mogu se mijenjati samo cijena i opis. Naslov, kategoriju i fotografije ne mijenjamo jer su ih kupci već vidjeli.";
export const EDIT_CONFLICT = "Promjena nije prihvaćena.";

// ── listing detail: state banner + the seller's phone ───────────────────────
export const SELLER_MEMBER_SINCE = "Član od";
export const SELLER_NO_PHONE = "Prodavatelj nije objavio broj telefona.";
export const LISTING_EXPIRED_TITLE = "Oglas je istekao";
export const LISTING_PAUSED_TITLE = "Oglas je trenutno pauziran";
export const LISTING_SUSPENDED_TITLE = "Oglas je na pregledu";
export const LISTING_REMOVED_TITLE = "Oglas je uklonjen";
export const LISTING_MESSAGE_DISABLED = "Ovaj oglas nije dostupan pa mu se ne može pisati. Postojeći razgovori i dalje rade.";

// ── account settings (/account/settings) ────────────────────────────────────
export const SETTINGS_HEADING = "Postavke računa";
export const SETTINGS_PROFILE = "Profil";
export const SETTINGS_CONTACT = "Kontakt";
export const SETTINGS_SIGNIN = "Prijava i sigurnost";
export const SETTINGS_CONNECTED = "Povezani računi";
export const SETTINGS_LINK = "Postavke";
export const SETTINGS_SAVED = "Spremljeno.";
export const SETTINGS_SAVED_LABEL = "Spremi";
export const PHONE_LABEL = "Broj telefona";
export const PHONE_PLACEHOLDER = "+385 91 234 5678";
export const PHONE_UNVERIFIED = "nije potvrđen";
export const PHONE_INVALID = "Unesite broj u međunarodnom obliku, npr. +385 91 234 5678.";
export const SHOW_PHONE_LABEL = "Prikaži broj telefona u mojim oglasima";
export const SHOW_PHONE_PREVIEW = "Kupci će vidjeti:";
export const SHOW_PHONE_HIDDEN_PREVIEW = "Kupci neće vidjeti vaš broj telefona.";
// ── the number, proved by SMS ──────────────────────────────────────────────
// Save the number first, then ask for the code: the code is sent to whatever is
// typed here, and only the code makes it the account's number.
// ── the number, proved by SMS ──────────────────────────────────────────────
// Enter the number, press ONE button, type the code it was texted. The code is
// sent to whatever is in the field, and only the code makes it the account's.
export const PHONE_VERIFY_CTA = "Potvrdi broj";
export const PHONE_VERIFY_SENT = "Poslali smo vam kod na";
export const PHONE_CODE_LABEL = "Kod iz poruke";
export const PHONE_CODE_PLACEHOLDER = "123456";
export const PHONE_CODE_SUBMIT = "Potvrdi kod";
// A text link, not a second button: once a code is out there is ONE thing to do
// (type it), and the way out of a message that never arrived should not look
// like a choice between two equal actions.
export const PHONE_CODE_RESEND = "Pošalji novi kod";
export const PHONE_VERIFIED_BADGE = "Broj je potvrđen";
export const PHONE_VERIFY_HINT =
  "Poslat ćemo vam šesteroznamenkasti kod na taj broj. Kod vrijedi 10 minuta i možete ga unijeti pet puta.";
// ── e-mail you can trust: verification, resets, changing the address ────────
export const EMAIL_CARD = "E-pošta";
export const EMAIL_VERIFIED_LINE = "Potvrđena";
export const EMAIL_UNVERIFIED_LINE = "Nije potvrđena";
export const EMAIL_VERIFY_HINT =
  "Poslali smo poveznicu na vašu adresu. Bez potvrde možete pregledavati oglase, ali ne možete objavljivati ni slati poruke.";
export const EMAIL_RESEND = "Pošalji ponovno";
export const EMAIL_RESENT = "Poslali smo novu poveznicu.";
export const EMAIL_PENDING_LINE = "Čeka potvrdu:";
export const EMAIL_CHANGE_LABEL = "Nova adresa e-pošte";
export const EMAIL_CHANGE_HINT =
  "Na novu adresu šaljemo poveznicu za potvrdu. Do tada se račun i dalje služi starom adresom.";
// The button that OPENS the change form says what the person wants to do; the
// one inside the form says what pressing it does. "Pošalji poveznicu" as the
// only label read as an instruction to send mail somewhere, not as the thing
// somebody came to this card for.
export const EMAIL_CHANGE_OPEN = "Promijeni adresu e-pošte";
export const EMAIL_CHANGE_SEND = "Pošalji poveznicu";
export const EMAIL_CHANGE_SENT = "Poslali smo poveznicu na novu adresu.";
export const EMAIL_CURRENT_PASSWORD = "Vaša lozinka (za potvrdu)";
export const EMAIL_TAKEN = "Ta adresa je već povezana s drugim računom.";

export const VERIFY_BANNER_TITLE = "Potvrdite svoju e-poštu";
export const VERIFY_BANNER_BODY = "Poslali smo vam poveznicu. Provjerite sandučić.";
export const VERIFY_PAGE_TITLE = "Potvrda e-pošte";
export const VERIFY_PAGE_WORKING = "Potvrđujemo vašu adresu…";
export const VERIFY_PAGE_DONE = "Vaša adresa je potvrđena. Hvala!";
export const VERIFY_PAGE_FAILED = "Poveznica je istekala ili je već iskorištena.";
export const VERIFY_PAGE_CTA = "Nastavi na oglase";

export const FORGOT_LINK = "Zaboravili ste lozinku?";
export const FORGOT_TITLE = "Nova lozinka";
export const FORGOT_HINT =
  "Upišite svoju adresu e-pošte i poslat ćemo vam poveznicu za postavljanje nove lozinke.";
export const FORGOT_SUBMIT = "Pošalji poveznicu";
export const FORGOT_SENT =
  "Ako ta adresa postoji u našem sustavu, poslali smo joj poveznicu za novu lozinku. Provjerite i mapu s neželjenom poštom.";
// The same sentence as a dialog title and body: asking for a reset link from the
// settings page used to do nothing visible at all, which reads as a broken
// button rather than as a letter already on its way.
export const FORGOT_SENT_TITLE = "Provjerite e-poštu";
export const DIALOG_CLOSE = "Zatvori";
export const RESET_TITLE = "Postavite novu lozinku";
export const RESET_HINT = "Odaberite novu lozinku. Time se odjavljuju svi ostali uređaji.";
export const RESET_SUBMIT = "Postavi lozinku";
export const RESET_DONE = "Lozinka je postavljena. Prijavite se s njom.";
export const RESET_FAILED = "Poveznica je istekala ili je već iskorištena. Zatražite novu.";
export const PASSWORD_FORGOT_HINT = "Ne sjećate se trenutne lozinke?";
export const PASSWORD_CURRENT = "Trenutna lozinka";
export const PASSWORD_NEW = "Nova lozinka";
export const PASSWORD_SET = "Postavi lozinku";
export const PASSWORD_CHANGE = "Promijeni lozinku";
export const PASSWORD_CHANGED = "Lozinka je promijenjena.";
export const PASSWORD_TOO_SHORT = "Lozinka mora imati barem 8 znakova.";
export const LINK_GOOGLE = "Poveži s Googleom";
export const LINK_FACEBOOK = "Poveži s Facebookom";
export const UNLINK = "Odvoji";
export const UNLINK_LAST_METHOD = "Ovo je jedini način prijave pa ga ne možemo odvojiti.";
export const PROVIDER_NOT_CONFIGURED = "Nije konfigurirano u ovoj instalaciji.";
export const CONNECTED_AS = "Povezano kao";
export const NOT_CONNECTED = "Nije povezano";

// ── selling: who bought it, and the buyer's confirmation ────────────────────
export const SALE_DIALOG_TITLE = "Kome ste prodali?";
export const SALE_DIALOG_HINT =
  "Odaberite osobu koja vam se javila o oglasu. Poslat ćemo joj poruku u chat da potvrdi kupnju; kad potvrdi, dobivate potvrđenu prodaju na svom profilu.";
export const SALE_OTHER = "Nekome drugome";
export const SALE_OTHER_HINT = "prodano izvan chata (telefonom ili uživo)";
export const SALE_CONFIRM = "Označi prodano";
export const SALE_CANCEL = "Odustani";
export const SALE_NO_CONTACTS = "Nitko vam se nije javio o ovom oglasu — odaberite 'Nekome drugome'.";
export const SALE_MESSAGE_TEMPLATE =
  "Označio sam oglas „{title}“ kao prodan. Ako ste ga kupili, potvrdite kupnju ovdje kako bi prodaja bila zabilježena.";
export const SALE_CONFIRM_BUTTON = "Potvrdi kupnju";
export const SALE_CONFIRMED = "Kupnja potvrđena";
export const SALE_CONFIRMED_HINT = "Hvala! Prodavatelj je dobio potvrđenu prodaju.";
export const SALE_AWAITING_CONFIRM = "Čeka potvrdu kupca";
/** On the seller's own sold row, in "Moji oglasi", where the confirmation
 *  lands — the verified sale is a fact about that listing, not a separate
 *  list of its own. */
export const SALE_VERIFIED_ON = "Potvrđena prodaja";
export const VERIFIED_SALES = "potvrđenih prodaja";
export const VERIFIED_SALES_ONE = "potvrđena prodaja";
export const VERIFIED_SALES_FEW = "potvrđene prodaje";
/** Croatian count agreement for confirmed sales: 1 → "potvrđena prodaja",
 *  2–4 (and 22–24) → "potvrđene prodaje", everything else → "potvrđenih
 *  prodaja". Getting this wrong is the kind of thing a native reader notices
 *  immediately, and it is the same rule the day counts already follow. */
export function verifiedSalesLabel(count: number): string {
  const mod100 = count % 100;
  if (mod100 >= 11 && mod100 <= 14) return VERIFIED_SALES;
  const mod10 = count % 10;
  if (mod10 === 1) return VERIFIED_SALES_ONE;
  if (mod10 >= 2 && mod10 <= 4) return VERIFIED_SALES_FEW;
  return VERIFIED_SALES;
}
export const LOADING = "Učitavanje…";
export const SOLD_CELEBRATION = "Prodaja potvrđena!";
export const SOLD_CELEBRATION_HINT = "Kupac je potvrdio kupnju.";
export const REMOVAL_QUOTA_LEFT = "Preostalo uklanjanja ovaj mjesec:";

// ── seller page (/seller/{id}) ──────────────────────────────────────────────
export const SELLER_PAGE_EYEBROW = "Prodavatelj";
export const SELLER_LISTINGS_HEADING = "Oglasi prodavatelja";
export const SELLER_LISTINGS_COUNT = "oglasa";
export const SELLER_LISTINGS_COUNT_ONE = "oglas";
export const SELLER_NO_LISTINGS = "Ovaj prodavatelj trenutačno nema aktivnih oglasa.";
export const SELLER_BACK_TO_LISTING = "Natrag na oglas";
export const SELLER_MEMBER_SINCE_PREFIX = "Na emptiju od";

// ── reporting a listing ──────────────────────────────────────────────────────
// A report is a signal a human reads, never an automatic punishment — the copy
// says so, because a person deciding whether to press the button deserves to
// know what happens next (and what does not).
export const REPORT_LISTING = "Prijavi oglas";
export const REPORT_REPORTED = "Prijavljeno";
export const REPORT_DIALOG_TITLE = "Prijavite oglas";
export const REPORT_DIALOG_HINT =
  "Recite nam što nije u redu. Prijavu čita moderator i odlučuje što dalje — oglas se ne uklanja automatski.";
export const REPORT_REASON_FRAUD = "Prevara ili obmana";
export const REPORT_REASON_COUNTERFEIT = "Krivotvorina";
export const REPORT_REASON_PROHIBITED = "Zabranjen ili nedopušten predmet";
export const REPORT_REASON_OTHER = "Nešto drugo";
export const REPORT_NOTE_LABEL = "Detalji (neobavezno)";
export const REPORT_NOTE_PLACEHOLDER = "Npr. ista fotografija se vrti na tri oglasa…";
export const REPORT_SUBMIT = "Pošalji prijavu";
export const REPORT_CANCEL = "Odustani";
export const REPORT_SENT = "Hvala — pregledat ćemo oglas.";
export const REPORT_SIGN_IN_HINT = "Za prijavu oglasa morate biti prijavljeni.";
export const REPORT_SIGN_IN_CTA = "Prijavite se";
export const REPORT_CLOSE = "Zatvori";

// ── unread messages ──────────────────────────────────────────────────────────
// Croatian count agreement, the same 2–4 rule the day and sale counts follow:
// 1 → "nepročitana", 2–4 (and 22–24) → "nepročitane", everything else →
// "nepročitanih".
export const UNREAD_ONE = "nepročitana";
export const UNREAD_FEW = "nepročitane";
export const UNREAD_MANY = "nepročitanih";
export function unreadWord(count: number): string {
  const mod100 = count % 100;
  if (mod100 >= 11 && mod100 <= 14) return UNREAD_MANY;
  const mod10 = count % 10;
  if (mod10 === 1) return UNREAD_ONE;
  if (mod10 >= 2 && mod10 <= 4) return UNREAD_FEW;
  return UNREAD_MANY;
}
/** "3 nepročitane" — what the messages heading and the badge tooltip say. */
export function unreadLabel(count: number): string {
  return `${count} ${unreadWord(count)}`;
}
export const UNREAD_BADGE_ARIA = "nepročitanih poruka";
/** The chat list is paged: a full page means there may be more, and the button
 *  says so instead of the list silently stopping. */
export const LOAD_MORE = "Učitaj još razgovora";

// ── "Obavijesti me" — saved searches and their alerts ────────────────────────
export const REMIND_ME = "Obavijesti me o novim oglasima";
export const REMIND_ME_ARIA = "Zaprimaj obavijest kad se pojavi novi oglas za ovu pretragu";
/** Signed in, and this exact search is already being watched. */
export const REMIND_ME_ACTIVE = "Pratimo ovu pretragu";
export const REMIND_ME_EDIT = "Uredi";
export const REMIND_ME_SAVING = "Spremam…";
/** A saved search is a filter set, so "everything" is not one. */
export const REMIND_ME_NEEDS_FILTER = "Odaberite barem jedan filtar pa vas možemo obavijestiti.";
export const REMIND_ME_SIGNED_OUT = "Za praćenje pretrage potrebna je prijava.";
export const REMIND_ME_SIGN_IN_CTA = "Prijavite se";
export const REMIND_ME_ERROR = "Pretragu nije bilo moguće spremiti. Pokušajte ponovno.";
export const REMIND_ME_CAP_HINT = "Možete pratiti najviše 10 pretraga.";

// ── "Obavijesti me za" (the account card) ───────────────────────────────────
// The section is what its rows DO, not what they are: each row is a standing
// "tell me when something matches this", and "Moje pretrage" read like a
// history of searches somebody had already run.
export const SAVED_SEARCHES_HEADING = "Obavijesti me za";
export const SAVED_SEARCHES_EMPTY =
  "Još ne pratite nijednu pretragu. Na stranici rezultata odaberite filtre i kliknite „Obavijesti me”.";
export const SAVED_SEARCHES_HINT =
  "Kad se pojavi novi oglas koji odgovara pretrazi, poslat ćemo vam e-mail. Najviše pet obavijesti dnevno po pretrazi, i nikad noću.";
// Pause/resume lives in the results page's "Uredi" popover now; the account
// card keeps only delete, and the label below is what makes a row paused from
// there legible here.
export const SAVED_SEARCH_PAUSE = "Pauziraj";
export const SAVED_SEARCH_RESUME = "Uključi";
export const SAVED_SEARCH_PAUSED = "Pauzirano";
export const SAVED_SEARCH_DELETE = "Obriši";
export const SAVED_SEARCH_OPEN = "Otvori pretragu";
export const SAVED_SEARCH_DELETE_CONFIRM = "Obrisati ovu pretragu? Obavijesti prestaju odmah.";
export const SAVED_SEARCHES_LOADING = "Učitavam obavijesti…";
export const SAVED_SEARCHES_ERROR = "Obavijesti se trenutačno ne mogu učitati.";

// ── recent searches (the search box's memory) ───────────────────────────────
export const RECENT_SEARCHES_HEADING = "Nedavne pretrage";
export const RECENT_SEARCHES_CLEAR = "Obriši povijest";
export const RECENT_SEARCH_FORGET = "Zaboravi ovu pretragu";
export const RECENT_SEARCHES_HINT = "Pretrage koje ste upisali u ovom pregledniku.";

// ── the listing page's two rows ─────────────────────────────────────────────
export const SIMILAR_HEADING = "Slični oglasi";
export const SIMILAR_SEE_MORE = "Vidi više";
export const SIMILAR_EMPTY_ROW = "";
// The slider's arrows. They are aria-labels only — the buttons are chevrons —
// and they say what moves ("the ads"), not "left/right", which a screen reader
// reading a Croatian page should not have to translate.
export const LISTING_ROW_PREV = "Prethodni oglasi";
export const LISTING_ROW_NEXT = "Sljedeći oglasi";

// ── the sell wizard's category suggestion ───────────────────────────────────
export const SELL_SUGGEST_LABEL = "Predlažemo";
export const SELL_SUGGEST_FROM_PHOTO = "prema vašoj fotografiji";
export const SELL_SUGGEST_CHANGE = "Promijeni";
export const SELL_SUGGEST_ACCEPT_ARIA = "Zadrži predloženu kategoriju";
export const SELL_SUGGEST_DISMISS = "Odabrat ću sam";

// ── reserving a listing ──────────────────────────────────────────────────────
// A hold is a DEADLINE, not a queue: the buyer asks for 1, 2 or 3 days, the
// seller accepts, and from that moment nobody else can reach the seller about
// that ad until it ends. The wording says "do" (until) rather than "za" (for),
// because the end is what the person needs to know.
export const STATE_RESERVED = "Rezervirano";
export const RESERVED_BADGE = "Rezervirano";
/** "Rezervirano do 3. 3. 2026." — never a raw timestamp (the UI-copy rule). */
export const RESERVED_UNTIL = "Rezervirano do";
/** "Rezervirano vama do 3. 3. 2026." — the holder sees a different sentence,
 *  and, more importantly, keeps their message box. */
export const RESERVED_TO_YOU_UNTIL = "Rezervirano vama do";

export const RESERVE_CTA = "Rezerviraj";
export const RESERVE_HEADING = "Rezervacija";
export const RESERVE_ASK = "Zatraži rezervaciju";
export const RESERVE_DAYS_LABEL = "Na koliko dana?";
export const RESERVE_FREE = "Besplatno";
export const RESERVE_REQUESTED = "Zahtjev čeka odgovor prodavatelja";
export const RESERVE_WITHDRAW = "Povuci zahtjev";
export const RESERVE_TTL_HINT = "Ako prodavatelj ne odgovori u 48 sati, zahtjev istječe sam.";
export const RESERVE_SIGNED_OUT = "Za rezervaciju je potrebna prijava.";
/** Closing the day picker. NOT "Odbij": that is the seller's answer to a
 *  request, and the same word for "I changed my mind about opening this" reads
 *  as a refusal that was never sent. */
export const RESERVE_PICK_CANCEL = "Odustani";
export const RESERVE_EXPLAIN =
  "Rezervacija je dogovor s prodavateljem: on je prihvaća, a vi se obvezujete kupiti. Dok traje, drugi kupci mu ne mogu pisati o ovom oglasu.";
export const RESERVE_ERROR = "Zahtjev nije poslan. Pokušajte ponovno.";
export const RESERVE_CAP_HINT = "Prodavatelj trenutno ima previše zahtjeva za ovaj oglas.";

/** The seller's side: the asks waiting for an answer. */
export const RESERVATIONS_HEADING = "Rezervacije";
export const RESERVATIONS_NONE = "Nema zahtjeva za rezervaciju.";
export const RESERVATIONS_PENDING = "Čeka odgovor";
export const RESERVATION_ACCEPT = "Prihvati";
export const RESERVATION_DECLINE = "Odbij";
export const RESERVATION_CANCEL = "Otkaži rezervaciju";
export const RESERVATION_BUYER_UNKNOWN = "Kupac";
/** The chat strip, from the seller's side. `{days}` is replaced by the client,
 *  because the number carries a Croatian plural ("2 dana", "1 dan") the string
 *  itself cannot know. */
export const RESERVATION_IS_ASKING = "Traži rezervaciju na {days}.";
export const RESERVATION_IS_HOLDING = "Rezervacija je prihvaćena do";
export const RESERVATION_DAYS_ASKED = "traži";
export const RESERVATION_ERROR = "Radnja nije uspjela. Pokušajte ponovno.";
/** What the API answers with when somebody else holds the listing; the composer
 *  shows it verbatim, so it is a sentence rather than a code. */
export const LISTING_RESERVED_MESSAGE = "Oglas je rezerviran; kontakt je moguć samo kupcu koji je rezervirao.";
export const RESERVATION_HELD_BY_OTHER = "Oglas je rezerviran za drugog kupca. Možete ga sačuvati i javit ćemo vam kad ponovno bude slobodan.";

// ── saving a listing ─────────────────────────────────────────────────────────
export const SAVE_LISTING = "Sačuvaj oglas";
export const SAVE_LISTING_ON = "Sačuvano";
export const SAVE_LISTING_ADD = "Sačuvaj";
export const SAVE_LISTING_REMOVE = "Ukloni iz sačuvanih";
export const SAVE_ERROR = "Nije spremljeno. Pokušajte ponovno.";
export const SAVE_CAP_HINT = "Imate najviše 500 sačuvanih oglasa. Uklonite neki prije nego što dodate novi.";
export const SAVED_HEADING = "Sačuvani oglasi";
export const SAVED_EMPTY = "Još nemate sačuvanih oglasa.";
export const SAVED_EMPTY_HINT = "Kliknite srce na oglasu koji želite sačuvati i vratite mu se kasnije — čak i ako ga netko rezervira ili proda. Srce na kartici uklanja oglas s ovog popisa.";
export const SAVED_ERROR = "Sačuvane oglase trenutačno nije moguće učitati.";
export const SAVED_COUNT_ONE = "sačuvan oglas";
export const SAVED_COUNT_MANY = "sačuvanih oglasa";
// The number beside a heart, read out by a screen reader (the digits themselves
// are the visible half). Croatian counts in threes from five — "1 put", "2
// puta", "5 puta" — which is why the plural is not a `> 1` test.
export const SAVED_TIMES_ONE = "put";
export const SAVED_TIMES_MANY = "puta";

// ── notification preferences (/account/settings) ────────────────────────────
export const SETTINGS_NOTIFICATIONS = "Obavijesti";
export const SETTINGS_NOTIFICATIONS_HINT =
  "Odaberite što želite primati. Potvrde računa (potvrda adrese, promjena lozinke) šalju se uvijek.";
export const SETTINGS_NOTIFY_SEARCH_ALERT = "Novi oglasi za moje pretrage";
export const SETTINGS_NOTIFY_SEARCH_ALERT_HINT = "Kad se pojavi oglas koji odgovara spremljenoj pretrazi.";
export const SETTINGS_NOTIFY_RESERVATION = "Rezervacije";
export const SETTINGS_NOTIFY_RESERVATION_HINT = "Zahtjevi za rezervaciju, prihvaćanja i odbijanja.";
export const SETTINGS_NOTIFY_SAVED_LISTING = "Sačuvani oglasi ponovno dostupni";
export const SETTINGS_NOTIFY_SAVED_LISTING_HINT = "Kad rezervacija na oglasu koji ste sačuvali završi.";
export const SETTINGS_NOTIFY_EMAIL = "E-pošta";
export const SETTINGS_NOTIFY_PUSH = "Push";
export const SETTINGS_NOTIFY_SAVED = "Obavijesti su spremljene.";
export const SETTINGS_NOTIFY_ERROR = "Postavku nije bilo moguće spremiti.";
export const SETTINGS_NOTIFY_LOADING = "Učitavam obavijesti…";
export const LISTING_RESERVED_TITLE = "Oglas je rezerviran";
/** The saved page's own line for an ad past its deadline. It is a WORD ON ITS
 *  OWN there ("Isteklo 20. rujna"), where `EXPIRED_ON` is a fragment of a
 *  sentence ("istekao 20. rujna") — Croatian capitalizes the first word of a
 *  line, and reusing the fragment would start the line with a lowercase letter. */
export const EXPIRED_LINE = "Isteklo";
