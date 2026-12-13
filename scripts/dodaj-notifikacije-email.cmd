@echo off
if "%~1"=="" goto usage
set "UID_="
for /f "usebackq delims=" %%i in (`docker compose exec -T mongo-users mongosh -u drive -p drive-dev-password --authenticationDatabase admin users --quiet --eval "var u=db.users.findOne({email:'%~1'}); print(u ? u._id.toString() : '')"`) do set "UID_=%%i"
if "%UID_%"=="" (
  echo Korisnik sa tim imejlom nije nadjen.
  exit /b 1
)
echo ID korisnika: %UID_%
docker compose exec -T cassandra cqlsh -e "INSERT INTO notifications.notifications (user_id, created_at, id, type, message) VALUES ('%UID_%', toTimestamp(now()), uuid(), 'SHARE', 'Probna notifikacija: podeljena je datoteka sa tobom');"
docker compose exec -T cassandra cqlsh -e "INSERT INTO notifications.notifications (user_id, created_at, id, type, message) VALUES ('%UID_%', toTimestamp(now()), uuid(), 'NEW_FILE', 'Probna notifikacija: dodata je nova datoteka u deljeni folder');"
docker compose exec -T cassandra cqlsh -e "INSERT INTO notifications.notifications (user_id, created_at, id, type, message) VALUES ('%UID_%', toTimestamp(now()), uuid(), 'NEW_VERSION', 'Probna notifikacija: otpremljena je nova verzija deljene datoteke');"
echo Gotovo. Osvezi stranicu sa notifikacijama.
exit /b 0
:usage
echo Upotreba: scripts\dodaj-notifikacije-email.cmd imejl@korisnika
exit /b 1