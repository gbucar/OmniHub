# OmniHub E2E testi

Zbirka ima **73 Playwright testov** za Chromium. Pokriva prijavo, navigacijo,
participante, študije, naprave, množični uvoz in avtenticiran PostgREST RPC.

## Zagon lokalno in v CI

Iz korena repozitorija zaženi isti ukaz kot GitHub Actions:

```bash
bash tests/e2e/run.sh
```

Potrebuješ Docker Compose v2 z lokalnim enginom ali rootless Podman z delujočim
Compose providerjem (`podman compose version`):

```bash
E2E_ENGINE=podman bash tests/e2e/run.sh
```

Lokalni Node.js, Playwright in `.env` niso potrebni. Potrebuješ dostop do
registrov slik in npm. Skript ustvari unikaten Compose projekt s svežo DB
in zasebnim omrežjem, brez objavljenih portov. Uporablja **samostojno**
`docker-compose.test.yml`; ne kombiniraj je s produkcijskim Compose fajlom.
Zažene samo TimescaleDB/PostGIS, PostgREST, dev admin dashboard in Playwright.

Skript v začasni direktorij kopira običajne migracije, izpusti deploy datoteke
`98*` in `99*` ter doda `tests/e2e/seed.sql` kot zadnji init hook. Ne bere `.env`,
ne zažene pipelines in ne spreminja checkouta ali obstoječe baze. En sintetični
ključ je uporabljen za podpis v bazi in preverjanje JWT v PostgREST. Ne zaganjaj
`seed.sql` ročno na obstoječi bazi. Skript po testih odstrani testne kontejnerje,
omrežje, DB volume in začasni direktorij. Ob napaki izpiše loge storitev.

### Izbira testov in poročila

Argumenti se posredujejo Playwrightu. Kontejnerski zagon lokalno in v CI
uporablja tri workerje in brez ponovitev; testi znotraj spec fajla tečejo zaporedno.

```bash
bash tests/e2e/run.sh specs/devices.spec.ts
bash tests/e2e/run.sh -g 'PRT-0[1-8]'
bash tests/e2e/run.sh -g API-01
E2E_ARTIFACTS_DIR=/tmp/omnihub-e2e-report bash tests/e2e/run.sh
```

Če nastaviš `E2E_ARTIFACTS_DIR`, skript pred čiščenjem tja kopira HTML poročilo
in `test-results` (ob napaki sta na voljo tudi posnetek in trace). Uporabi nov
direktorij za vsak zagon. CI shrani artefakte ob napaki. `API-01` od kontejnerja
dobi `POSTGREST_URL=http://postgrest:3000` in se prijavi s fixture adminom;
preveri HTTP 400 in SQLSTATE `22023` za neveljavne vrednosti ter HTTP 204 za
neprazen username.

## Testni podatki

`tests/e2e/seed.sql` pripravi deterministične fixture:

| Entiteta | Število | Detajli |
|----------|---------|---------|
| Admin | 1 | `admin_user` / `admin_geslo_123` |
| Participanti | 5 | `test_participant_1`–`test_participant_5` (geslo `test123`) |
| Študije | 2 | Test Study Alpha, Test Study Beta |
| Senzorji | 2 | Test Sensor Alpha (ATMOTUBE_PRO), Test Sensor Beta (ATMOAIR_V2) |
| Ownerships | 3 | Dva participanta na Alpha, eden na Beta |
| Data streams | 10 | Pet na senzor |
| Lokacije | 2 | Ljubljana, Maribor |
| Observations | 10 | Pet meritev na časovno točko za Sensor Alpha |

## Dodajanje testov

1. Dodaj `.spec.ts` v `tests/e2e/specs/` in uporabi ID `XXX-NN` (npr. `DEV-01`).
2. Za avtenticirane UI teste uporabi `authenticatedPage` iz `fixtures/auth.ts`.
3. Uporabljaj semantične selektorje, kot sta `getByRole('button', { name: 'Create' })`
   in `getByLabel('Username')`. Skupni helperji so v `helpers/selectors.ts`.
4. Za nove zapise uporabi unikatne identifikatorje; spec fajli si delijo eno
   svežo bazo na zagon.
