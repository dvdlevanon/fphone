# Ideas (out of scope for now)

Notes for later phases. Not decisions unless marked.

## Responsiveness is the first requirement (David, 2026-12-11)
The phone must keep up with the user, like Android and iOS. Typing must never wait for the phone.

Hypothesis (David): today's Linux phone stacks started on the PC, so fast response was never a design
goal; on a PC the hardware hides it. **Unverified**, but consistent with what we saw:
- Phosh and Plasma use desktop toolkits (GTK4, Qt) and desktop services (GNOME/KDE session, 85 services on Phosh).
- Re-showing an app whose process is already running took 1–2 s on Phosh.
- The same RK3399 runs Android and ChromeOS acceptably, so the hardware alone doesn't explain it (common knowledge, **not measured by us**).

What phone OSes do differently (general knowledge, to verify when we design):
- The input → screen path has top priority, separate from app work (dedicated input and render threads, compositor first).
- Apps start from a pre-warmed template process (Android's zygote) instead of from scratch.
- Hidden apps stay in memory and are frozen, not killed, so they come back instantly.

Measurable targets to set later (numbers TBD, measure on this hardware):
- touch → pixel latency
- keypress → glyph on screen
- re-show a backgrounded app
- cold start of an app

## Accounts: connect your life, without lock-in (David, 2026-12-11)
- Users expect to sign in once and have mail, contacts, calendar, chats and photos just appear.
- **No forced provider.** Gmail must work (David's life is there), but as one provider among others, never required.
- **Decouple by capability.** Signing in to a provider does not hand it everything. Each capability is
  routed separately, by the user: e.g. Gmail for mail + contacts + calendar, but photo backup goes elsewhere
  (own server, Nextcloud, Immich, none). Today Google couples these; F-Phone should not.
- Prefer open protocols so any provider fits: IMAP/SMTP or JMAP (mail), CardDAV (contacts), CalDAV (calendar),
  WebDAV/S3-style for files and photos. Google offers IMAP, CardDAV and CalDAV with OAuth (general knowledge, **verify**).
- Fits the core-services model: `accounts` owns credentials; `mail`, `contacts`, `calendar`, `photos.backup`
  are separate versioned interfaces, each bound to the provider the user picked.
- Prior art to study: GNOME Online Accounts (`goa-daemon` was running on Phosh; it has per-account toggles for
  mail/calendar/contacts/files), Android's account + sync adapters.
- **Hard one: WhatsApp.** No official API or client for personal accounts on Linux that we know of (**unverified**).
  Matrix bridges or the web client are possible routes; needs research.

## Migration from Android (David, 2026-12-11)
- First users are early adopters and idealists. Make switching easy, or they won't switch.
- **Android first.** Bring over contacts, SMS/call history, photos, calendar, and the list of apps (with F-Phone equivalents where they exist).
- **Or don't migrate at all, yet:** keep the Android phone and **sync continuously** with it, so F-Phone can be tried
  alongside the daily phone and becomes the main one gradually.
- **Other sources (iOS, etc.):** not built by us. Design the migration/sync layer as a plugin interface so others can add them.
- Ties into accounts (above): much of a user's "life" comes along by connecting the same providers (mail, contacts, calendar).

## Strategy: software first (David, 2026-12-11)
- Hardware support is chicken-and-egg: vendors support platforms with users, and users come to platforms with good software.
- F-Phone does not try to solve hardware. It builds the missing half: a phone-native OS that people want to use, on hardware that already runs mainline Linux.
- "Pine64 did the hardware half (open, mainline-friendly phones); nobody has done the phone-native software half."
- Consequence: keep the hardware layer thin and portable (Nura base, mainline kernel), so F-Phone can move to better devices as they appear.
