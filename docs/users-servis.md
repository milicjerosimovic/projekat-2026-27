# Users servis

## Model podataka (MongoDB, baza `users`)

**users**

| Polje | Tip | Opis |
|---|---|---|
| `_id` | ObjectId | identifikator |
| `firstName`, `lastName` | string | ime i prezime |
| `email` | string | jedinstven indeks, čuva se malim slovima |
| `passwordHash` | string | bcrypt (cost 12), so je deo heša |
| `role` | string | `RK` redovan korisnik, `A` administrator |
| `active` | bool | `true` tek posle potvrde registracije |
| `quotaBytes`, `usedBytes` | int64 | kvota i zauzeće skladišta |
| `passwordChangedAt` | date | polazna tačka za istek (60 dana) i pravilo "bar 1 dan stara" |
| `tokensValidAfter` | date | JWT izdati pre ovog trenutka se odbijaju |
| `failedLogins`, `lockedUntil` | int, date | zaštita od pogađanja lozinke |
| `createdAt` | date | |

**tokens** (potvrda registracije, OTP, reset lozinke, magični link): `userId`, `type` (`confirm`, `otp`, `reset`, `magic`), `tokenHash` (HMAC-SHA256, nikad sirova vrednost), `attempts`, `used`, `expiresAt` (TTL indeks), `createdAt`.

**revoked_tokens** (odjava): `jti`, `expiresAt` (TTL indeks).

**quota_requests**: `userId`, `userEmail`, `requestedBytes`, `status` (`PENDING`, `APPROVED`, `REJECTED`), `createdAt`, `processedAt`, `processedBy`. Delimični jedinstveni indeks na `userId` za status `PENDING` garantuje najviše jedan zahtev koji čeka obradu po korisniku.

## Stilovi komunikacije

| Od | Ka | Stil |
|---|---|---|
| Pretraživač | nginx (HTTPS, port 3443) | HTTPS, statički JavaScript klijent |
| nginx | Users servis | sinhrono, REST/JSON preko HTTP-a unutar Docker mreže (putanje `/api/`) |
| Users servis | MongoDB | sinhrono, MongoDB protokol |
| Users servis | SMTP (MailHog) | slanje imejlova; za potvrdu, reset i magični link asinhrono (goroutine), za OTP sinhrono |

## Rute

| Metoda i putanja | Pristup | Zahtev |
|---|---|---|
| `POST /api/users/register` | javno | 1.1 |
| `POST /api/users/confirm` | javno | 1.1 |
| `POST /api/users/login`, `POST /api/users/login/otp` | javno | 1.2 |
| `POST /api/users/logout` | prijavljen | 1.2 |
| `POST /api/users/password/change` | prijavljen | 1.2 |
| `POST /api/users/password/forgot`, `POST /api/users/password/reset` | javno | 1.2 |
| `POST /api/users/magic-link/request`, `POST /api/users/magic-link/login` | javno | 1.3 |
| `GET /api/users/me` | prijavljen | 1.2, 1.8 |
| `POST /api/users/quota-requests`, `GET /api/users/quota-requests` | prijavljen | 1.8 |
| `GET /api/users/admin/users` | administrator | 1.8, 2.17 |
| `GET /api/users/admin/quota-requests` | administrator | 1.8 |
| `POST /api/users/admin/quota-requests/{id}/approve`, `.../reject` | administrator | 1.8 |
| `GET /health` | javno | provera rada |

## Gde je šta ispunjeno

| Zahtev | Realizacija |
|---|---|
| 1.1 | jedinstven imejl (indeks), jaka lozinka (server i klijent), potvrda preko imejla, podrazumevana kvota, istek lozinke posle 60 dana |
| 1.2 | lozinka + OTP, odjava (opoziv `jti`), promena lozinke (bar 1 dan stara), reset preko imejla, blokada prijave posle isteka lozinke |
| 1.3 | magični link: jednokratan, važi `MAGIC_TTL`, isti odgovor za svaki imejl; prijava njime zaobilazi OTP jer je pristup imejlu drugi faktor |
| 1.8 | zahtev za povećanje kvote, administrator vidi korisnike sa kvotom i zauzećem i obrađuje zahteve; odobravanje podiže kvotu (`$max`, nikad ne smanjuje) |
| 2.4 | sve iz env promenljivih (`internal/config`, `docker-compose.yml`, `.env.example`); nginx klijenta takođe (`USERS_UPSTREAM`, `PUBLIC_HTTPS_PORT`) |
| 2.17 | JWT provera na svakom zaštićenom zahtevu, `requireRole` za administratorske rute (403 + log), ograničenje broja zahteva po IP adresi, po korisniku i strožije na prijavi/registraciji (429); token se čuva samo u memoriji pretraživača, ništa u `localStorage` |
| 2.18 | validacija na serveru i u klijentu (whitelist imena, imejl, dužine, lozinka, 6-cifreni kod), enkodovanje izlaza (`encoding/json`, `textContent`, CSP), tipizirani upiti (zaštita od NoSQL injection-a) |
| 2.19 | HTTPS između pretraživača i nginx-a, bcrypt sa solju, osetljivi podaci u telu POST zahteva. HTTPS između servisa nije uključen (to je zahtev za ocenu 7) |

## Demo nalozi

Lozinka za sve (promenljiva `DEMO_PASSWORD`): `Demo!Lozinka2026`. Administrator: `admin@drive.local` / `Admin-Drive-2026!`.

mika, zika, pera, laza, nikola, jovana, ana, marko, sara, ivan (`@example.com`) su obični aktivni korisnici. `istekla@example.com` ima isteklu lozinku, a `nepotvrdjen@example.com` nije potvrđen. Mika, Pera i Ana imaju zahtev za kvotu koji čeka obradu.

Svaki imejl (potvrda, OTP, reset, magični link) vidi se u MailHog-u na `http://localhost:8025`.

## Scenariji za odbranu

1. **Registracija:** nova registracija sa slabom lozinkom (klijent i server odbijaju), pa sa jakom, imejl u MailHog-u, potvrda, prijava sa OTP-om.
2. **Odjava:** posle odjave isti token daje 401.
3. **Istek lozinke:** u `.env` postaviti `PASSWORD_MAX_AGE=2m` i `PASSWORD_MIN_AGE=1m`, pokrenuti, sačekati 2 minuta, prijava vraća "lozinka je istekla", pa magični link ili reset.
4. **Magični link:** "Povrati nalog", link iz MailHog-a, prijava bez lozinke; isti link drugi put se odbija.
5. **Kvota:** prijava kao `mika`, zahtev za veću kvotu; prijava kao admin, odobravanje; kvota se menja.
6. **Kontrola pristupa:** `curl -k -H "Authorization: Bearer <token običnog korisnika>" https://localhost:3443/api/users/admin/users` vraća 403.
7. **Zaštita od DoS-a:** `./scripts/dos-demo.sh` pokazuje 401 odgovore, a posle limita 429.
