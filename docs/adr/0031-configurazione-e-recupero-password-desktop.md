# 0031 — Configurazione dal pannello e recupero della password sull'edizione desktop

- **Stato:** accettato
- **Data:** 2026-12-03
- **Sezioni della specifica:** `docs/spec/29-edizione-desktop-e-app-mobile.md`, `docs/spec/16-utenti-ruoli-e-autenticazione.md`

## Contesto

L'edizione desktop costruisce la configurazione del core da una mappa fissa (`desktop.DesktopConfig`), non
dall'ambiente del processo, così l'app si comporta allo stesso modo su ogni PC. Ne seguono due problemi
segnalati dai gestori:

- **Nessuna posta in uscita.** `ARENILE_SMTP_URL` e `ARENILE_MAIL_FROM` non arrivano mai al core: conferme,
  promemoria e avvisi non partono. Un gestore su Windows non sa impostare variabili d'ambiente, e anche se
  lo facesse il launcher le ignorerebbe.
- **Nessun recupero della password.** Il reset via email della sezione 16.2 non esiste, la CLI `arenile`
  non è installata con l'app e il token del primo avvio vale solo finché non esistono utenti. Chi dimentica la
  password perde l'accesso ai propri dati.

Inoltre molti gestori, al primo avvio, credono che l'email richiesta venga inviata a Coste360.

Alternative scartate:

- leggere le variabili d'ambiente del processo sulla desktop: rompe il profilo fisso e non risolve il
  problema (il gestore non le sa impostare);
- un editor libero di tutte le variabili: permetterebbe di cambiare indirizzo, cartella dati, edizione o
  `ARENILE_DEV`, cioè proprio ciò che il profilo fisso protegge;
- reset via email anche sulla desktop: richiede la posta già configurata, e l'email del primo avvio spesso
  non è una casella letta.

## Decisione

**Configurazione dal pannello.** La pagina *Impostazioni dell'app desktop* ha una sezione *Configurazione*
(`GET/PUT /api/desktop/v1/configuration`) con:

- *Posta in uscita*: server, porta, sicurezza (`starttls`, `tls`, `none`), utente, password, mittente, e il
  pulsante *Invia email di prova* (`POST /api/desktop/v1/configuration/mail-test`). Il launcher compone
  `ARENILE_SMTP_URL` (`smtp://`, `smtps://`, `?tls=none`) e `ARENILE_MAIL_FROM`.
- *Avanzate*: solo le variabili utili sul PC del lido, con tipo e validazione: `ARENILE_LOG_LEVEL`,
  `ARENILE_REQUIRE_TOTP_FOR_OWNERS`, `ARENILE_WEBHOOKS_ALLOW_PRIVATE`,
  `ARENILE_WEBHOOK_ATTEMPT_RETENTION_DAYS` e `ARENILE_SESSION_IDLE_TIMEOUT`.

**Uscita automatica dopo inattività.** `ARENILE_SESSION_IDLE_TIMEOUT` è una variabile nuova del core, valida anche
sull'edizione server: la durata di una sessione del pannello senza attività (predefinita `168h`, da `15m` a
`720h`; il limite assoluto di 30 giorni resta). Sulla desktop si sceglie tra 15 minuti, 1 ora, 8 ore,
1 giorno, 7 giorni e 30 giorni. I cookie di sessione e CSRF durano quanto il limite assoluto e non più quanto
la durata d'inattività: non vengono rinnovati a ogni richiesta, quindi con una durata breve il browser li
avrebbe cancellati durante il lavoro. È il server che fa scadere la sessione inattiva.

Conseguenze:

- Con il valore predefinito il comportamento cambia: un utente attivo (almeno una richiesta ogni 7 giorni)
  resta collegato fino a 30 giorni. Prima usciva dopo 7, perché il cookie scadeva 7 giorni dopo l'accesso
  anche se la sessione sul server veniva prolungata.
- Conta come attività solo ciò che fa l'utente. Le richieste che il pannello fa da solo (aggiornamenti
  periodici di notifiche, stati di stampa e messaggi, avviso di aggiornamento, modalità di prova, dati per
  l'uso offline) inviano l'header `X-Arenile-Background: 1`: sono autenticate come le altre ma non prolungano
  la sessione. Lo stesso header parte su ogni richiesta inviata quando nessuno ha toccato mouse, tastiera o
  schermo nell'ultimo minuto (per esempio le ricariche dei dati causate dagli eventi in tempo reale, come una
  prenotazione online). Senza questa distinzione un pannello lasciato aperto non uscirebbe mai. L'header è una
  dichiarazione del client: ometterlo può solo tenere viva la propria sessione, come farebbe qualunque
  richiesta, e non dà accesso a nulla.
- Il flusso di eventi in tempo reale (SSE) non conta come attività e, a ogni heartbeat, ricontrolla la
  sessione senza prolungarla: quando scade o viene revocata il flusso si chiude.
- La durata configurata vale anche per le sessioni già aperte: a ogni richiesta il server confronta l'ultima
  attività con il valore corrente, quindi abbassarlo fa uscire subito chi è inattivo da più tempo.

I valori stanno in `<cartella dati>/desktop-config.json`; la password SMTP è cifrata con la chiave segreta
dell'installazione (`crypto.KeyRing`, la stessa che sta nel portachiavi del sistema) e non torna mai al
browser. Le voci sono una lista chiusa: `DesktopConfig` le aggiunge alla mappa fissa e le chiavi del
profilo (indirizzo, URL, cartella dati, chiave, edizione, telemetria, migrazioni) vincono sempre. La
validazione è quella del core (`config.Parse` sulla mappa risultante), quindi un valore che l'edizione server
rifiuterebbe è rifiutato anche qui. Salvare riavvia il server interno con lo stesso percorso del ripristino
di un backup. L'edizione server non cambia: continua a leggere l'ambiente.

**Recupero della password sulla desktop.** Chi usa il PC ha già il database, i backup e la chiave nel
portachiavi: può comunque fare tutto. Il recupero quindi non chiede un secondo fattore, ma garantisce che
avvenga davanti a quel PC:

1. *Password dimenticata?* nella pagina di accesso (solo edizione desktop e solo se il browser è su
   loopback; dalla rete locale la pagina spiega di usare il PC dove è installato Arenile) e *Reimposta
   password…* nel menu dell'app chiamano `POST /api/desktop/v1/password-recovery/request`.
2. Il launcher genera un token monouso (256 bit, 15 minuti, uno solo valido alla volta) e apre
   `/admin/recover#token=...` nella finestra dell'app o nel browser predefinito. Finché un token è valido una
   nuova richiesta riapre la pagina con lo stesso token e la stessa scadenza; uno nuovo nasce solo quando
   nessuno è valido (scaduto o consumato). Il token non torna mai a chi ha fatto la richiesta: una pagina web
   estranea che chiamasse l'indirizzo locale farebbe solo apparire la pagina sullo schermo, senza invalidare
   un recupero in corso (richieste HTTP limitate a una ogni 5 secondi; la voce del menu dell'app, azione di
   chi è davanti al PC, non ha questo limite). Lo stesso vale se un titolare, con *webhook verso la rete
   locale* attivo (`ARENILE_WEBHOOKS_ALLOW_PRIVATE`), puntasse un webhook su questo indirizzo: l'effetto
   sarebbe lo stesso, innocuo.
3. La pagina elenca gli utenti attivi (`.../accounts`), il gestore sceglie l'utente e la nuova password
   (`POST /api/desktop/v1/password-recovery`). In una transazione: nuova password, secondo fattore disattivato
   per quell'utente, sessioni chiuse, voce `user.password_recovered` nel registro delle attività. Il token si
   consuma solo se l'operazione riesce; poi l'utente è collegato.

Tutte le operazioni `/api/desktop/v1/password-recovery*` passano da `middleware.LoopbackOnly` (peer TCP e
`Host` di loopback) e rispondono `404` sull'edizione server; il listener della rete locale non le espone.

**Email del primo avvio.** La pagina del primo avvio dice in modo esplicito che l'email è solo il nome con
cui si accede ad Arenile su quel PC: resta nel database locale, non viene inviata a Coste360 né ad altri, e
può essere anche un indirizzo che non riceve posta.

## Conseguenze

- Positive: la desktop invia email senza toccare l'ambiente di Windows o macOS; un gestore che dimentica la
  password rientra in un minuto senza perdere dati; nessun nuovo segreto fuori dal portachiavi.
- Negative: salvare la configurazione interrompe per qualche secondo il server interno (le postazioni in rete
  locale si ricollegano da sole); il reset via email della sezione 16.2 resta da fare per l'edizione server.
- Verifiche: test di `DesktopConfig` (le chiavi del profilo non si sovrascrivono, le voci fuori lista sono
  ignorate, la password non compare in `desktop-config.json` né nei log), test del token di recupero (monouso,
  scadenza, consumato solo a successo), test HTTP di loopback e `404` sull'edizione server, test del servizio
  (sessioni chiuse, TOTP disattivato, audit), test Vitest delle pagine.
