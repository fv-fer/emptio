/**
 * @emptio/i18n — every user-facing string in the emptio frontends (web + mobile),
 * as named constants. This is the single file where UI copy lives.
 *
 * Values are Croatian; brand names, API paths and the example email stay as-is.
 */

// ── brand & metadata ─────────────────────────────────────────────────────────
export const BRAND_NAME = "emptio";
export const META_TITLE = "emptio · kupujte i prodajte u blizini";
export const META_DESCRIPTION =
  "Prototip tržnice oglasâ — kontaktirajte prodavatelje izravno, bez online plaćanja.";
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
export const AVATAR_INITIALS = "AK";

// ── top navigation ───────────────────────────────────────────────────────────
export const NAV_MESSAGES = "Poruke";
export const NAV_SELL = "Prodaj";
export const NAV_ACCOUNT_ARIA_LABEL = "Račun";

// ── footer ───────────────────────────────────────────────────────────────────
export const FOOTER_NOTICE = "© emptio · bez plaćanja u aplikaciji · sigurno se nađite · ";
export const FOOTER_SIGN_IN_LINK = "prijavite se";

// ── home ─────────────────────────────────────────────────────────────────────
export const HOME_HERO_LEAD = "Kupujte i prodajte";
export const HOME_HERO_ACCENT = "u blizini";
export const HOME_SUBTITLE =
  "Pošaljite poruku prodavatelju, nađite se i platite osobno. Bez blagajne, bez naknada.";
export const HOME_SEARCH_PLACEHOLDER = "Što tražite?";
export const HOME_SEARCH_BUTTON = "Traži";
export const HOME_CATEGORIES_HEADING = "Kategorije";
export const RECOMMENDED_HEADING = "Preporučeno";
export const POOL_LABEL = "skup · ";
export const RECOMMENDATIONS_EMPTY =
  "Ovdje još nema ničega — poslužuje li gateway preporuke na :8080?";

// ── search page ──────────────────────────────────────────────────────────────
export const RESULTS_HEADING = "Rezultati";
export const RESULTS_FOR_PREFIX = " za „";
export const RESULTS_QUOTE_END = "”";
export const RESULTS_FOUND_SUFFIX = " pronađeno";
export const NO_MATCHES = "Nema pogodaka — probajte s manje riječi.";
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
export const SEND_BUTTON = "Pošalji";

// ── sell flow (web wizard + mobile scaffold) ─────────────────────────────────
export const SELL_STEPS = ["Osnovno", "Kategorija", "Detalji", "Lokacija", "Pregled"] as const;
export const WHAT_ARE_YOU_SELLING_PLACEHOLDER = "Što prodajete?";
export const DESCRIPTION_OPTIONAL_PLACEHOLDER = "Opis — neobavezno";
export const ADD_PHOTOS_BUTTON = "+ Dodaj fotografije";
export const UPLOADING_STATUS = "učitavanje…";
export const PHOTO_READY_STATUS = "fotografija spremna";
export const RETRY_UPLOAD_LINK = "ponovi učitavanje";
export const PICK_CATEGORY_HINT = "Odaberite kategoriju do posljednje razine.";
export const NO_ATTRIBUTE_FIELDS = "Ova kategorija nema dodatnih polja.";
export const ATTR_OPTIONAL_SUFFIX = " · neobavezno";
export const SELECT_PLACEHOLDER = "Odaberite…";
export const DESCRIPTION_LABEL = "Opis";
export const CITY_LABEL = "Grad";
export const SELECT_CITY_PLACEHOLDER = "Odaberite grad…";
export const NEIGHBOURHOOD_LABEL = "Kvart";
export const NEIGHBOURHOOD_OPTIONAL = "Neobavezno";
export const PRICE_LABEL = "Cijena · €";
export const PRICE_EXAMPLE_PLACEHOLDER = "340";
export const PRICE_IN_EUR_PLACEHOLDER = "Cijena u €";
export const CONDITION_NEW_LABEL = "Novo";
export const CONDITION_LIKE_NEW_LABEL = "Kao novo";
export const CONDITION_GOOD_LABEL = "Dobro";
export const CONDITION_PARTS_LABEL = "Za dijelove";
/** Keys are the raw condition values persisted to the listings API. */
export const CONDITION_LABELS: Record<string, string> = {
  "new": CONDITION_NEW_LABEL,
  "like-new": CONDITION_LIKE_NEW_LABEL,
  "good": CONDITION_GOOD_LABEL,
  "parts": CONDITION_PARTS_LABEL,
};
export const REVIEW_TITLE_LABEL = "Naslov:";
export const REVIEW_CATEGORY_LABEL = "Kategorija:";
export const REVIEW_PRICE_LABEL = "Cijena:";
export const REVIEW_PHOTOS_READY_LABEL = "Spremne fotografije:";
export const YOUR_AD_IS_LIVE = "Vaš oglas je objavljen";
export const LISTING_ID_PREFIX = "ID oglasa ";
export const VIEW_LISTING = "Pogledaj oglas";
export const BACK_BUTTON = "Natrag";
export const CONTINUE_BUTTON = "Nastavi";
export const PUBLISHING_STATUS = "Objavljivanje…";
export const PUBLISH_AD_BUTTON = "Objavi oglas";
export const POST_AN_AD_TITLE = "Postavi oglas";
export const AD_PUBLISHED_ALERT = "Oglas je objavljen";
export const PUBLISH_FAILED_ALERT = "Objava nije uspjela";
export const UNKNOWN_ERROR_FALLBACK = "nepoznata greška";
export const MEDIA_PIPELINE_NOTE =
  "Ovdje slijedi učitavanje fotografija — media pipeline je već spojen u @emptio/api.";

// ── listing detail ───────────────────────────────────────────────────────────
export const MESSAGE_SELLER_BUTTON = "Pošalji poruku prodavatelju";
export const OPENING_STATUS = "Otvaranje…";
export const SAFETY_NOTE = "Bez plaćanja unutar aplikacije — dogovorite siguran susret na javnom mjestu.";

// ── mobile tabs ──────────────────────────────────────────────────────────────
export const TAB_HOME = "Početna";
export const TAB_SEARCH = "Traži";
export const TAB_SELL = "Prodaj";
export const TAB_CHATS = "Razgovori";
export const TAB_ACCOUNT = "Račun";

// ── mobile search ────────────────────────────────────────────────────────────
export const SEARCH_EMPTY_HINT = "Upišite pojam za pretragu — rezultati dolaze s GET /search.";

// ── mobile feed ──────────────────────────────────────────────────────────────
export const WELCOME_BACK_TITLE = "Dobro došli natrag.";
