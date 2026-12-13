# projekat-2026-27
## Pokretanje

Potrebni programi: Docker Desktop (mora biti pokrenut) i Git.

1. Kloniraj repozitorijum:
   ```
   git clone https://github.com/milicjerosimovic/projekat-2026-27.git
   cd projekat-2026-27
   ```
2. Napravi fajl sa podešavanjima iz šablona:

   Windows (cmd):
   ```
   copy .env.example .env

3. Pokreni sve:
   ```
   docker compose up --build
   ```
4. Otvori **https://localhost:3443**.
5. Zaustavljanje: `Ctrl + C`, pa `docker compose down`.


## Notifikacije: ručno dodavanje za nove korisnike (Windows)

Notifikacije se za sada pune **ručno**, direktno u bazu (zahtev 1.7). Novoregistrovan nalog nema nijednu notifikaciju, pa mu ih treba dodati jednom. Automatsko pravljenje notifikacija kad neko podeli fajl nije još urađeno (zahtev 1.12).

Ovo se radi **samo za nove korisnike**, jedanput po nalogu. Ponovno pokretanje za isti nalog dodaje još tri notifikacije.

### Koraci

1. Pokreni projekat (`docker compose up -d`) i sačekaj da svi servisi budu `Up`.
2. Registruj nalog i potvrdi ga linkom iz MailHog-a (http://localhost:8025).
3. U glavnom folderu projekta pokreni:

```
scripts\dodaj-notifikacije-email.cmd imejl@korisnika
```

Primer:

```
scripts\dodaj-notifikacije-email.cmd prvi@drive.local
```

Skripta sama nađe korisnika po imejlu i ubaci tri probne notifikacije (`SHARE`, `NEW_FILE`, `NEW_VERSION`). Treba da ispiše `ID korisnika: ...` i `Gotovo`.

4. Prijavi se tim nalogom, otvori https://localhost:3443/notifications-ui/ i osveži stranicu (Ctrl + Shift + R).

Ako ispiše `Korisnik sa tim imejlom nije nadjen`, proveri da je nalog potvrđen i da je imejl tačno ukucan.

### Provera šta je u bazi

```
docker compose exec cassandra cqlsh -e "SELECT user_id, type, message FROM notifications.notifications;"
```

Svaki korisnik vidi samo svoje notifikacije, jer gateway ID korisnika uzima iz tokena.

### Napomene

- Skripta koristi razvojnu lozinku Mongo baze iz `.env.example`. Ako je lozinka promenjena u `.env`, izmeni je i u skripti.
- `docker compose down -v` briše sve podatke, uključujući notifikacije, pa ih posle toga treba ponovo dodati.

   
 ## Adrese


|---|---|
| Prijava i registracija | https://localhost:3443 |
| Files (folderi i otpremanje) | https://localhost:3443/files-ui/ |
| Notifikacije | https://localhost:3443/notifications-ui/ |
| MailHog (imejlovi i kodovi za prijavu) | http://localhost:8025 |

Adresa `http://localhost:3000` automatski preusmerava na HTTPS.

Files i Notifikacije se otvaraju tek **posle prijave** (u istom browseru). Servisi i baze nisu otvoreni direktno ka računaru, već samo kroz nginx i gateway (`https://localhost:3443/api/...`).
## Upozorenje browsera (Advanced)

Aplikacija radi preko HTTPS-a sa razvojnim sertifikatom koji se pravi automatski pri prvom pokretanju. Zato će browser upozoriti da veza nije privatna. To je očekivano.

1. Klikni **Advanced** (**Napredno**).
2. Klikni **Proceed to localhost** (**Nastavi na localhost**).

Ako treba novi sertifikat, obriši folder `certs` i ponovo pokreni `docker compose up --build`.

scripts\dodaj-notifikacije.cmd ID_KORISNIKA
