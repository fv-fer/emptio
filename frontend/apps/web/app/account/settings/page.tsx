"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import Link from "next/link";
import { ApiError } from "@emptio/api";
import type {
  AuthUser, NotificationChannel, NotificationKind, NotificationPref, ProviderLink,
} from "@emptio/api";
import { gwClient } from "@/lib/gateway";
import {
  ACCOUNT_MEMBER_SINCE, ACCOUNT_TYPE_ROW, AUTH_DISPLAY_NAME_LABEL, AUTH_EMAIL_LABEL, BUSINESS_ACCOUNT_LABEL,
  CONNECTED_AS, DIALOG_CLOSE, EMAIL_CARD, EMAIL_CHANGE_HINT, EMAIL_CHANGE_LABEL, EMAIL_CHANGE_OPEN,
  EMAIL_CHANGE_SEND,
  EMAIL_CHANGE_SENT, EMAIL_CURRENT_PASSWORD, EMAIL_PENDING_LINE, EMAIL_RESEND, EMAIL_RESENT,
  EMAIL_UNVERIFIED_LINE, EMAIL_VERIFIED_LINE, EMAIL_VERIFY_HINT, FORGOT_LINK, FORGOT_SENT,
  FORGOT_SENT_TITLE, PASSWORD_FORGOT_HINT, LINK_FACEBOOK, LINK_GOOGLE, LOADING_PROFILE,
  NOT_CONNECTED, NOT_SIGNED_IN_ON_DEVICE, PASSWORD_CHANGED, PASSWORD_CURRENT,
  PASSWORD_CHANGE, PASSWORD_NEW, PASSWORD_SET, PASSWORD_TOO_SHORT, PERSON_ACCOUNT_LABEL,
  PHONE_CODE_LABEL, PHONE_CODE_PLACEHOLDER, PHONE_CODE_RESEND, PHONE_CODE_SUBMIT,
  PHONE_INVALID, PHONE_LABEL, PHONE_PLACEHOLDER, PHONE_UNVERIFIED, PHONE_VERIFIED_BADGE,
  PHONE_VERIFY_CTA, PHONE_VERIFY_HINT, PHONE_VERIFY_SENT,
  PROVIDER_NOT_CONFIGURED, SETTINGS_CONNECTED, SETTINGS_CONTACT, SETTINGS_HEADING,
  SETTINGS_PROFILE, SETTINGS_SAVED, SETTINGS_SIGNIN, SHOW_PHONE_LABEL,
  EDIT_SAVE, SHOW_PHONE_HIDDEN_PREVIEW, SHOW_PHONE_PREVIEW, SIGN_IN,
  SOMETHING_WENT_WRONG, UNLINK, UNLINK_LAST_METHOD, EDIT_CANCEL,
  SETTINGS_NOTIFICATIONS, SETTINGS_NOTIFICATIONS_HINT, SETTINGS_NOTIFY_EMAIL,
  SETTINGS_NOTIFY_ERROR, SETTINGS_NOTIFY_LOADING, SETTINGS_NOTIFY_PUSH,
  SETTINGS_NOTIFY_RESERVATION, SETTINGS_NOTIFY_RESERVATION_HINT,
  SETTINGS_NOTIFY_SAVED_LISTING, SETTINGS_NOTIFY_SAVED_LISTING_HINT,
  SETTINGS_NOTIFY_SEARCH_ALERT, SETTINGS_NOTIFY_SEARCH_ALERT_HINT,
} from "@emptio/i18n";
import { formatPhone } from "@/lib/phone";
import { providerAccessToken, providerConfigured, type Provider } from "@/lib/providers";

/** The server's sentence for a conflict, or a generic line. The D10 refusals
 *  (identity taken, last sign-in method) are written in Croatian precisely so
 *  they can be shown here verbatim. */
function message(err: unknown, fallback: string): string {
  return (err instanceof ApiError && err.serverMessage) || fallback;
}

/** sameNumber compares two typed numbers the way the service does — spaces,
 *  parentheses, dashes and dots are formatting, and `00385…` is `+385…` — so the
 *  badge is about the NUMBER and not about how somebody typed it.
 *
 *  This exists because the badge is per-number, not per-account: `phone_verified`
 *  says the number on the SERVER was confirmed, and a form that keeps saying
 *  "verified" while somebody edits the field to a different number is worse than
 *  no badge at all. Found in the browser, not in a test. */
function sameNumber(a: string, b: string): boolean {
  const norm = (s: string) => {
    const stripped = s.replace(/[\s()\-.]/g, "");
    return stripped.startsWith("00") ? "+" + stripped.slice(2) : stripped;
  };
  return norm(a) !== "" && norm(a) === norm(b);
}

export default function SettingsPage() {
  const [user, setUser] = useState<AuthUser | null>(null);
  const [signedOut, setSignedOut] = useState(false);
  const [name, setName] = useState("");
  const [phone, setPhone] = useState("");
  const [showPhone, setShowPhone] = useState(true);

  useEffect(() => {
    let alive = true;
    gwClient()
      .me()
      .then((u) => {
        if (!alive) return;
        setUser(u);
        setName(u.name ?? "");
        // Stored as E.164, shown the way a person reads a number.
        setPhone(formatPhone(u.phone ?? ""));
        setShowPhone(u.show_phone ?? true);
      })
      .catch(() => { if (alive) setSignedOut(true); });
    return () => { alive = false; };
  }, []);

  if (signedOut) {
    return (
      <div className="mx-auto max-w-md rounded-xl border border-dashed border-bdr p-10 text-center" style={{ marginTop: 40 }}>
        <p className="lead" style={{ margin: "0 auto 22px" }}>{NOT_SIGNED_IN_ON_DEVICE}</p>
        <Link href="/auth" className="btn btn-primary">{SIGN_IN}</Link>
      </div>
    );
  }
  if (!user) return <p className="text-center text-muted" style={{ marginTop: 40 }}>{LOADING_PROFILE}</p>;

  const apply = (u: AuthUser) => {
    setUser(u);
    setName(u.name ?? "");
    setPhone(formatPhone(u.phone ?? ""));
    setShowPhone(u.show_phone ?? true);
  };

  return (
    <div className="section">
      <h1 style={{ marginBottom: 6 }}>{SETTINGS_HEADING}</h1>
      <p className="meta" style={{ marginBottom: 24 }}>{user.email}</p>

      <div className="settings-grid">
        <ProfileSection user={user} name={name} onName={setName} onSaved={apply} />
        <ContactSection
          phone={phone} savedPhone={user.phone ?? ""} showPhone={showPhone}
          phoneVerified={user.phone_verified ?? false}
          onPhone={setPhone} onShowPhone={setShowPhone} onSaved={apply}
        />
        <EmailSection user={user} onChanged={apply} />
        <PasswordSection hasPassword={user.has_password ?? true} email={user.email} />
        {/* The notification switches live here because this is where a person
            looks for "what does this site send me", and because the two kinds
            this feature adds (reservations, saved listings) are useless without
            a way to turn them off. */}
        <NotificationsSection />
        <ProvidersSection user={user} onChanged={apply} />
      </div>
    </div>
  );
}

/** Shared shell: one card, its own pending/error state, and a save button that
 *  disables itself while in flight (the gateway allows 100 requests a minute,
 *  and a double save would write twice). */
function Card({
  title, hint, children, onSave, label, disabled,
}: {
  title: string;
  hint?: string;
  children: ReactNode;
  onSave?: () => Promise<void>;
  label?: string;
  disabled?: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const [ok, setOk] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    if (!onSave) return;
    setBusy(true);
    setOk(false);
    setError(null);
    try {
      await onSave();
      setOk(true);
    } catch (e) {
      setError(message(e, SOMETHING_WENT_WRONG));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="settings-card">
      <h2>{title}</h2>
      {hint ? <p className="meta" style={{ marginBottom: 14 }}>{hint}</p> : null}
      {children}
      {onSave ? (
        <div className="settings-actions">
          <button type="button" className="btn btn-primary" onClick={() => void save()} disabled={busy || disabled}>
            {busy ? "…" : (label ?? EDIT_SAVE)}
          </button>
          {ok ? <span className="meta">{SETTINGS_SAVED}</span> : null}
        </div>
      ) : null}
      {error ? <p className="form-error show" role="alert" style={{ marginTop: 12 }}>{error}</p> : null}
    </section>
  );
}

function ProfileSection({
  user, name, onName, onSaved,
}: {
  user: AuthUser;
  name: string;
  onName: (v: string) => void;
  onSaved: (u: AuthUser) => void;
}) {
  return (
    <Card
      title={SETTINGS_PROFILE}
      onSave={async () => { onSaved(await gwClient().updateMe({ name })); }}
      disabled={name.trim() === "" || name.trim() === (user.name ?? "")}
    >
      <div className="field">
        <label htmlFor="st-name">{AUTH_DISPLAY_NAME_LABEL}</label>
        <input id="st-name" className="input" type="text" value={name} maxLength={120}
          onChange={(e) => onName(e.target.value)} />
      </div>
      <div className="p-meta-line"><span>{AUTH_EMAIL_LABEL}</span><span>{user.email}</span></div>

      <div className="p-meta-line"><span>{ACCOUNT_TYPE_ROW}</span>
        <span>{user.account_type === "business" ? BUSINESS_ACCOUNT_LABEL : PERSON_ACCOUNT_LABEL}</span></div>
      {user.created_at ? (
        <div className="p-meta-line"><span>{ACCOUNT_MEMBER_SINCE}</span>
          <span className="num">{new Date(user.created_at).getFullYear()}.</span></div>
      ) : null}
    </Card>
  );
}

function ContactSection({
  phone, savedPhone, showPhone, phoneVerified, onPhone, onShowPhone, onSaved,
}: {
  phone: string;
  savedPhone: string;
  showPhone: boolean;
  phoneVerified: boolean;
  onPhone: (v: string) => void;
  onShowPhone: (v: boolean) => void;
  onSaved: (u: AuthUser) => void;
}) {
  // Verified means "the number IN THIS FIELD is the one the server confirmed".
  // Typing a different number un-verifies it on screen immediately, which is
  // also what saving that number does to it in the database.
  const verifiedHere = phoneVerified && sameNumber(phone, savedPhone);
  const inputRef = useRef<HTMLInputElement>(null);

  /** The field takes digits and a leading "+", and shows them grouped. Letters
   *  are simply not accepted (a phone field that lets you type "abc" and only
   *  complains after a round trip is a form that argues with its user), and the
   *  caret is put back after the same NUMBER OF DIGITS it was behind, because
   *  grouping only ever inserts characters. */
  function onPhoneInput(e: React.ChangeEvent<HTMLInputElement>) {
    const el = e.target;
    const caret = el.selectionStart ?? el.value.length;
    const digitsBefore = (el.value.slice(0, caret).match(/\d/g) ?? []).length;
    onPhone(formatPhone(el.value));
    requestAnimationFrame(() => {
      const input = inputRef.current;
      if (!input) return;
      let seen = 0;
      let pos = input.value.length;
      for (let i = 0; i < input.value.length; i++) {
        if (/\d/.test(input.value[i])) seen++;
        if (seen === digitsBefore) { pos = i + 1; break; }
      }
      input.setSelectionRange(pos, pos);
    });
  }

  return (
    <Card
      title={SETTINGS_CONTACT}
      onSave={async () => { onSaved(await gwClient().updateMe({ phone, show_phone: showPhone })); }}
    >
      <div className="field">
        <label htmlFor="st-phone">{PHONE_LABEL}</label>
        <input id="st-phone" ref={inputRef} className="input" type="tel" inputMode="tel"
          value={phone} placeholder={PHONE_PLACEHOLDER}
          onChange={onPhoneInput} />
        {/* A number nobody proved used to be the end of the story ("nije
            potvrđen"). Now it is the start of one: the badge is what the SMS
            flow below turns green. */}
        {phone ? (
          verifiedHere
            ? <span className="meta" style={{ color: "var(--success)" }}>✓ {PHONE_VERIFIED_BADGE}</span>
            : <span className="meta">{PHONE_UNVERIFIED}</span>
        ) : null}
        <span className="meta">{PHONE_INVALID}</span>
      </div>

      {phone ? <PhoneCode phone={phone} verified={verifiedHere} onVerified={onSaved} /> : null}

      <label className="check-line">
        <input type="checkbox" checked={showPhone} onChange={(e) => onShowPhone(e.target.checked)} />
        {SHOW_PHONE_LABEL}
      </label>
      <p className="meta">
        {showPhone && phone ? `${SHOW_PHONE_PREVIEW} ${formatPhone(phone)}` : SHOW_PHONE_HIDDEN_PREVIEW}
      </p>
    </Card>
  );
}

/** PhoneCode is "Potvrdi broj": ask for a 6-digit code by SMS, then hand it
 *  back. The number only becomes the account's when the code comes back, which
 *  is why this sits next to the field rather than inside the save button — the
 *  code is sent to what is typed here, saved or not.
 *
 *  It is its own component because it has its own state machine (idle → sent →
 *  done) and its own two errors, and cramming it into the card's single
 *  save-on-click path would make both harder to follow.
 *
 *  One button, and it changes meaning with the state: "Potvrdi broj" asks for a
 *  message, "Potvrdi kod" checks one. Two buttons side by side ("check" and
 *  "ask again") read as a choice between equal actions, which they are not —
 *  one of them is the thing that finishes the job. Sending another code is
 *  still possible, as a link under the button, where it reads as the fallback
 *  it is. */
function PhoneCode({
  phone, verified, onVerified,
}: {
  phone: string;
  verified: boolean;
  onVerified: (u: AuthUser) => void;
}) {
  const [sent, setSent] = useState(false);
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // A new number is a new code: keeping the old input around would let somebody
  // type the previous number's code into the next flow.
  useEffect(() => { setSent(false); setCode(""); setError(null); }, [phone]);

  async function request() {
    setBusy(true);
    setError(null);
    try {
      await gwClient().requestPhoneCode(phone);
      setSent(true);
    } catch (e) {
      setError(message(e, SOMETHING_WENT_WRONG));
    } finally {
      setBusy(false);
    }
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      onVerified(await gwClient().verifyPhoneCode(phone, code.trim()));
      setSent(false);
      setCode("");
    } catch (e) {
      setError(message(e, SOMETHING_WENT_WRONG));
    } finally {
      setBusy(false);
    }
  }

  if (verified) return null;

  if (!sent) {
    return (
      <div className="field" style={{ marginTop: -4 }}>
        <p className="meta" style={{ marginBottom: 10 }}>{PHONE_VERIFY_HINT}</p>
        <button className="btn btn-secondary btn-sm" type="button" disabled={busy} onClick={request}>
          {PHONE_VERIFY_CTA}
        </button>
        {error ? <p className="form-error show" style={{ marginTop: 10 }}>{error}</p> : null}
      </div>
    );
  }

  return (
    <form onSubmit={submit} className="field" style={{ marginTop: -4 }}>
      <p className="meta" style={{ marginBottom: 10 }}>
        {PHONE_VERIFY_SENT} {formatPhone(phone)}.
      </p>
      <label htmlFor="st-phone-code">{PHONE_CODE_LABEL}</label>
      <input id="st-phone-code" className="input num" inputMode="numeric" autoComplete="one-time-code"
        maxLength={6} placeholder={PHONE_CODE_PLACEHOLDER} value={code} style={{ maxWidth: 160 }}
        onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))} />
      <div style={{ display: "flex", alignItems: "center", gap: 12, marginTop: 10 }}>
        <button className="btn btn-secondary btn-sm" type="submit" disabled={busy || code.length !== 6}>
          {PHONE_CODE_SUBMIT}
        </button>
        <button type="button" className="btn btn-xs resend-btn" disabled={busy} onClick={request}>
          {PHONE_CODE_RESEND}
        </button>
      </div>
      {error ? <p className="form-error show" style={{ marginTop: 10 }}>{error}</p> : null}
    </form>
  );
}

function PasswordSection({ hasPassword, email }: { hasPassword: boolean; email?: string }) {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [busy, setBusy] = useState(false);
  const [ok, setOk] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [forgotBusy, setForgotBusy] = useState(false);
  const [forgotSent, setForgotSent] = useState(false);

  // Escape closes the confirmation, like every other layer in the app.
  useEffect(() => {
    if (!forgotSent) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setForgotSent(false); };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [forgotSent]);

  /** "Zaboravili ste lozinku?" from settings: it mails the same link the login
   *  page's flow does, and then SAYS SO. Firing it silently left the person
   *  staring at an unchanged card, unable to tell a working button from a dead
   *  one — and the answer is deliberately the same whether or not the address
   *  exists (the service always answers 202), which is exactly what the dialog
   *  says. */
  async function forgot() {
    setForgotBusy(true);
    setError(null);
    try {
      await gwClient().forgotPassword(email ?? "");
      setForgotSent(true);
    } catch (e) {
      setError(message(e, SOMETHING_WENT_WRONG));
    } finally {
      setForgotBusy(false);
    }
  }

  async function submit() {
    setBusy(true);
    setOk(false);
    setError(null);
    try {
      await gwClient().changePassword({
        ...(hasPassword ? { current_password: current } : {}),
        new_password: next,
      });
      setOk(true);
      setCurrent("");
      setNext("");
    } catch (e) {
      setError(message(e, SOMETHING_WENT_WRONG));
    } finally {
      setBusy(false);
    }
  }

  const tooShort = next.length > 0 && next.length < 8;

  return (
    <Card title={SETTINGS_SIGNIN}>
      {hasPassword ? (
        <div className="field">
          <label htmlFor="st-cur">{PASSWORD_CURRENT}</label>
          <input id="st-cur" className="input" type="password" value={current} autoComplete="current-password"
            onChange={(e) => setCurrent(e.target.value)} />
        </div>
      ) : null}
      <div className="field">
        <label htmlFor="st-new">{PASSWORD_NEW}</label>
        <input id="st-new" className="input" type="password" value={next} autoComplete="new-password"
          onChange={(e) => setNext(e.target.value)} />
        {tooShort ? <span className="meta">{PASSWORD_TOO_SHORT}</span> : null}
      </div>
      <div className="settings-actions">
        <button type="button" className="btn btn-primary" disabled={busy || tooShort || next === "" ||
          (hasPassword && current === "")} onClick={() => void submit()}>
          {busy ? "…" : (hasPassword ? PASSWORD_CHANGE : PASSWORD_SET)}
        </button>
        {ok ? <span className="meta">{PASSWORD_CHANGED}</span> : null}
      </div>
      {/* The way out when the CURRENT password is the thing that is lost: a
          mailed link, which is also the only path that works when the account
          has no password at all. */}
      {hasPassword ? (
        <p className="meta" style={{ marginTop: 12 }}>
          {PASSWORD_FORGOT_HINT}{" "}
          <button type="button" className="link-btn" disabled={forgotBusy} onClick={() => void forgot()}>
            {forgotBusy ? "…" : FORGOT_LINK}
          </button>
        </p>
      ) : null}
      {error ? <p className="form-error show" role="alert" style={{ marginTop: 12 }}>{error}</p> : null}

      {forgotSent ? (
        <div className="modal-backdrop open" role="presentation" onClick={() => setForgotSent(false)}>
          <div className="modal" role="dialog" aria-modal="true" aria-label={FORGOT_SENT_TITLE}
               onClick={(e) => e.stopPropagation()}>
            <h3 style={{ fontSize: 17, marginBottom: 6 }}>{FORGOT_SENT_TITLE}</h3>
            <p className="meta" style={{ marginBottom: 0 }}>{FORGOT_SENT}</p>
            <div className="modal-actions">
              <button type="button" className="btn btn-primary" onClick={() => setForgotSent(false)}>
                {DIALOG_CLOSE}
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </Card>
  );
}

/** E-pošta: the address, whether it is confirmed, an address change waiting for
 *  its link, and the two actions that belong with it ("send it again", "move the
 *  account to a new address").
 *
 * The change is a REQUEST: nothing about the account moves until the link mailed
 * to the NEW address is opened, so a typo cannot lock anybody out — which is why
 * this card can offer the action without a confirmation dialog. */
function EmailSection({ user, onChanged }: { user: AuthUser; onChanged: (u: AuthUser) => void }) {
  const [open, setOpen] = useState(false);
  const [newEmail, setNewEmail] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const verified = user.email_verified !== false;
  const pending = user.pending_email ?? "";

  async function resend() {
    setBusy(true);
    setError(null);
    try {
      await gwClient().resendVerification();
      setDone(true);
    } catch (e) {
      setError(message(e, SOMETHING_WENT_WRONG));
    } finally {
      setBusy(false);
    }
  }

  async function change() {
    setBusy(true);
    setError(null);
    try {
      onChanged(await gwClient().requestEmailChange(newEmail.trim(), password));
      setDone(true);
      setOpen(false);
      setNewEmail("");
      setPassword("");
    } catch (e) {
      setError(message(e, SOMETHING_WENT_WRONG));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title={EMAIL_CARD}>
      <div className="p-meta-line">
        <span>{user.email}</span>
        <span className={verified ? "meta" : "meta myad-pending"}>
          {verified ? EMAIL_VERIFIED_LINE : EMAIL_UNVERIFIED_LINE}
        </span>
      </div>
      {pending ? <p className="meta">{EMAIL_PENDING_LINE} <strong>{pending}</strong></p> : null}
      {!verified ? (
        <>
          <p className="meta" style={{ marginTop: 8 }}>{EMAIL_VERIFY_HINT}</p>
          <button type="button" className="btn btn-xs btn-primary" style={{ marginTop: 10 }}
                  disabled={busy} onClick={() => void resend()}>
            {busy ? "…" : done ? EMAIL_RESENT : EMAIL_RESEND}
          </button>
        </>
      ) : null}

      {open ? (
        <div style={{ marginTop: 16, display: "grid", gap: 10 }}>
          <p className="meta">{EMAIL_CHANGE_HINT}</p>
          <label className="meta" htmlFor="st-newemail">{EMAIL_CHANGE_LABEL}</label>
          <input id="st-newemail" className="input" type="email" value={newEmail}
                 onChange={(e) => setNewEmail(e.target.value)} />
          {/* Required only when there IS a password: a Google-only account has
              just proved itself with the provider. */}
          {user.has_password !== false ? (
            <>
              <label className="meta" htmlFor="st-emailpw">{EMAIL_CURRENT_PASSWORD}</label>
              <input id="st-emailpw" className="input" type="password" autoComplete="current-password"
                     value={password} onChange={(e) => setPassword(e.target.value)} />
            </>
          ) : null}
          <div className="settings-actions">
            <button type="button" className="btn btn-primary"
                    disabled={busy || !newEmail.includes("@") || (user.has_password !== false && !password)}
                    onClick={() => void change()}>
              {busy ? "…" : EMAIL_CHANGE_SEND}
            </button>
            <button type="button" className="btn btn-secondary" onClick={() => setOpen(false)}>{EDIT_CANCEL}</button>
          </div>
        </div>
      ) : (
        <button type="button" className="btn btn-xs btn-secondary" style={{ marginTop: 12 }}
                onClick={() => { setOpen(true); setDone(false); }}>
          {EMAIL_CHANGE_OPEN}
        </button>
      )}

      {done && !open ? <p className="meta" role="status" style={{ marginTop: 10 }}>{EMAIL_CHANGE_SENT}</p> : null}
      {error ? <p className="form-error show" role="alert" style={{ marginTop: 12 }}>{error}</p> : null}
    </Card>
  );
}

function ProvidersSection({
  user, onChanged,
}: {
  user: AuthUser;
  onChanged: (u: AuthUser) => void;
}) {
  const [busy, setBusy] = useState<Provider | null>(null);
  const [error, setError] = useState<string | null>(null);
  const links = user.provider_links ?? [];
  const linked = (p: Provider): ProviderLink | undefined => links.find((l) => l.provider === p);
  // Unlinking the last way in would lock the owner out; the server refuses it,
  // and the button says so before it is clicked.
  const isLastMethod = (p: Provider) =>
    !user.has_password && links.filter((l) => l.provider !== p).length === 0;

  async function link(p: Provider) {
    setBusy(p);
    setError(null);
    try {
      const token = await providerAccessToken(p);
      onChanged(await gwClient().linkProvider(p, token));
    } catch (e) {
      setError(message(e, SOMETHING_WENT_WRONG));
    } finally {
      setBusy(null);
    }
  }

  async function unlink(p: Provider) {
    setBusy(p);
    setError(null);
    try {
      onChanged(await gwClient().unlinkProvider(p));
    } catch (e) {
      setError(message(e, UNLINK_LAST_METHOD));
    } finally {
      setBusy(null);
    }
  }

  const row = (p: Provider, label: string) => {
    const l = linked(p);
    const configured = providerConfigured(p);
    return (
      <div className="provider-row" key={p}>
        <div>
          <strong style={{ fontSize: 14 }}>{label}</strong>
          <p className="meta">
            {l ? `${CONNECTED_AS} ${l.email ?? p}` : configured ? NOT_CONNECTED : PROVIDER_NOT_CONFIGURED}
          </p>
        </div>
        {l ? (
          <button type="button" className="btn btn-xs btn-secondary" disabled={busy === p || isLastMethod(p)}
            title={isLastMethod(p) ? UNLINK_LAST_METHOD : undefined}
            onClick={() => void unlink(p)}>
            {UNLINK}
          </button>
        ) : (
          <button type="button" className="btn btn-xs btn-primary" disabled={busy === p || !configured}
            onClick={() => void link(p)}>
            {label}
          </button>
        )}
      </div>
    );
  };

  return (
    <Card title={SETTINGS_CONNECTED} hint={isLastMethodHint(links.length, user.has_password ?? true)}>
      {row("google", LINK_GOOGLE)}
      {row("facebook", LINK_FACEBOOK)}
      {error ? <p className="form-error show" role="alert" style={{ marginTop: 12 }}>{error}</p> : null}
    </Card>
  );
}

/** One line explaining WHEN the unlink button is disabled — it is the only
 *  reason a connected account cannot be detached. */
function isLastMethodHint(links: number, hasPassword: boolean): string | undefined {
  return !hasPassword && links === 1 ? UNLINK_LAST_METHOD : undefined;
}

/** What this account is willing to be told, and by which channel.
 *
 * Absent means ENABLED (the service says so), so this renders three kinds the
 * person can switch and one — account confirmations — that has no switch at all
 * and is simply stated. Marketing is deliberately absent: there is no newsletter
 * to switch off yet, and a switch for a letter nobody sends is a lie.
 *
 * Every flip saves immediately rather than collecting into a "Spremi" button:
 * these are switches, and a switch that needs confirming reads as broken. */
function NotificationsSection() {
  const [prefs, setPrefs] = useState<NotificationPref[] | null>(null);
  const [busy, setBusy] = useState<string>("");
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    gwClient().notificationPrefs()
      .then((p) => { if (alive) setPrefs(p); })
      .catch(() => { if (alive) setPrefs([]); });
    return () => { alive = false; };
  }, []);

  // Absent = on, which is the service's own rule: a person who has never opened
  // this page wants their alerts.
  const enabled = (kind: string, channel: string) =>
    !(prefs ?? []).some((p) => p.kind === kind && p.channel === channel && !p.enabled);

  async function flip(kind: NotificationKind, channel: NotificationChannel, next: boolean) {
    const key = kind + "|" + channel;
    setBusy(key);
    setError(null);
    try {
      setPrefs(await gwClient().setNotificationPref({ kind, channel, enabled: next }));
    } catch {
      setError(SETTINGS_NOTIFY_ERROR);
    } finally {
      setBusy("");
    }
  }

  const rows: { kind: NotificationKind; label: string; hint: string }[] = [
    { kind: "search_alert", label: SETTINGS_NOTIFY_SEARCH_ALERT, hint: SETTINGS_NOTIFY_SEARCH_ALERT_HINT },
    { kind: "reservation", label: SETTINGS_NOTIFY_RESERVATION, hint: SETTINGS_NOTIFY_RESERVATION_HINT },
    { kind: "saved_listing", label: SETTINGS_NOTIFY_SAVED_LISTING, hint: SETTINGS_NOTIFY_SAVED_LISTING_HINT },
  ];

  return (
    <Card title={SETTINGS_NOTIFICATIONS} hint={SETTINGS_NOTIFICATIONS_HINT}>
      {prefs === null ? (
        <p className="meta">{SETTINGS_NOTIFY_LOADING}</p>
      ) : (
        <table className="notif-table">
          <thead>
            <tr>
              <th scope="col">{SETTINGS_NOTIFICATIONS}</th>
              <th scope="col" className="sw">{SETTINGS_NOTIFY_EMAIL}</th>
              <th scope="col" className="sw">{SETTINGS_NOTIFY_PUSH}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.kind}>
                <td>
                  {r.label}
                  <span className="hint">{r.hint}</span>
                </td>
                {(["email", "push"] as NotificationChannel[]).map((ch) => (
                  <td key={ch} className="sw">
                    <input
                      type="checkbox"
                      checked={enabled(r.kind, ch)}
                      disabled={busy === r.kind + "|" + ch}
                      aria-label={r.label + " · " + (ch === "email" ? SETTINGS_NOTIFY_EMAIL : SETTINGS_NOTIFY_PUSH)}
                      onChange={(e) => void flip(r.kind, ch, e.target.checked)}
                    />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {error ? <p className="form-error show" role="alert" style={{ marginTop: 12 }}>{error}</p> : null}
    </Card>
  );
}
