## 29. Edizione desktop e app mobile

Due modi in più per usare Arenile, pensati per chi lavora soprattutto in cassa e per lo staff in spiaggia. Entrambi riusano il core senza duplicarlo.

### 29.0 Modi di installazione

Ogni lido ha **un solo server**, che contiene l'archivio. Le soluzioni si distinguono per dove gira quel server; i client si collegano tutti allo stesso modo.

| Dove gira il server | Internet | Prenotazione online | Note |
|---|---|---|---|
| **Online**: VPS, hosting o Docker | necessaria | sì | La soluzione standard (sezione 24). |
| **Desktop locale**: app desktop sul PC della cassa | non necessaria | no | Sezione 29.1, con modalità rete locale per gli altri dispositivi. |
| **Server in sede**: mini PC, NAS o Raspberry Pi nel lido, con Docker | facoltativa | solo se esposto su internet (dominio o tunnel) | Stessa immagine dell'installazione online. |
| **Hosting gestito da Coste360 (Arenile Pro)** | necessaria | sì | Offerta commerciale futura per chi non vuole gestire un server, riservata al licenziante dalla BSL (sezione 26). |

**Client**, validi per ogni soluzione:
- il browser (pannello web, nessuna installazione);
- l'app desktop in modalità remota (29.1), con il ponte verso stampante e registratore telematico;
- l'app mobile (29.2).

**Esclusi:** i modelli ibridi con sincronizzazione tra due server, come desktop offline più VPS (vedi 29.1, *Limiti voluti*). Per passare da una soluzione all'altra si usano backup e `arenile restore`.

**Arenile Pro.** L'hosting gestito è un prodotto separato, con un repository privato distinto (`coste360/arenile-pro`). Comprende il pannello di controllo per creare e aggiornare le istanze, i backup centralizzati, i domini e la fatturazione. Il pro **non è un fork**: importa il core come modulo Go e lo estende solo attraverso i punti di estensione pubblici (`pkg/ext` e un costruttore pubblico dell'applicazione, da introdurre con un ADR quando servirà). Il core di questo repository resta completo e gratuito per chi gestisce da sé i propri stabilimenti. Nessuna funzione necessaria alla gestione di un lido è riservata al pro.

La documentazione (M4) presenta questa tabella nella pagina "Scegli come installare Arenile".

### 29.1 Edizione desktop (tutto in uno, senza server online)

**Obiettivo:** un lido che oggi usa il quaderno scarica un file, fa doppio clic e gestisce prenotazioni, mappa, abbonati e cassa dal PC della cassa, senza internet, senza VPS e senza configurazione.

**Cosa contiene**
- Lo stesso binario del server (core, migrazioni, SQLite, pannello e pagina pubblica incorporati) più un piccolo *launcher* con una finestra propria e un'icona nella barra di sistema.
- Piattaforme: Windows (`.exe` con installer, x64 e ARM64), macOS (`.app` in `.dmg`, Apple Silicon e Intel), Linux (AppImage).
- Dati nella cartella utente del sistema operativo (`%APPDATA%\Arenile`, `~/Library/Application Support/Arenile`, `~/.local/share/arenile`), non accanto all'eseguibile.

**Comportamento**
- All'avvio il launcher esegue le migrazioni, avvia il server su `127.0.0.1` con una porta libera e apre il pannello **in una finestra propria dell'app** (il webview del sistema: WKWebView su macOS, WebView2 su Windows), senza passare dal browser. Il browser resta facoltativo: voce *Apri nel browser* nel menu, opzione `-browser` all'avvio. Su Linux, e su Windows senza il runtime WebView2, il pannello si apre nel browser predefinito.
- La finestra ha icona nel Dock o nella barra delle applicazioni, titolo "Arenile", dimensione minima, posizione e dimensioni ricordate tra un avvio e l'altro. Un secondo avvio porta in primo piano la finestra già aperta invece di avviare una seconda copia.
- Su macOS l'app ha il menu standard: *Arenile* (Informazioni, Impostazioni, Nascondi, Esci ⌘Q), *Modifica* (Annulla, Ripeti, Taglia, Copia, Incolla, Seleziona tutto), *Vista* (Ricarica ⌘R, ingrandimento, *Apri nel browser*), *Finestra* (Riduci, Zoom, Porta in primo piano).
- Chiusura della finestra: su macOS la finestra si nasconde e l'app resta nella barra dei menu e nel Dock (si riapre da lì); *Esci* chiude l'app con il backup di uscita e l'arresto della rete locale. Su Windows chiudere la finestra chiude l'app, salvo l'impostazione *Alla chiusura della finestra resta attivo nella barra di sistema* (falsa di default; consigliata con la modalità rete locale attiva).
- Download (CSV, corrispettivi, esportazioni) e stampa (riepilogo di chiusura della cassa) funzionano dentro la finestra: i file vanno nella cartella Download con una notifica; i collegamenti verso altri siti (documentazione, Stripe) si aprono nel browser predefinito.
- Menu della barra di sistema: *Apri pannello*, *Apri nel browser*, *Backup ora*, *Apri cartella dati*, *Avvio automatico all'accensione*, *Reimposta password…*, *Esci*.
- Primo avvio: creazione guidata dell'utente owner nella finestra dell'app (nessun comando da terminale), poi configurazione guidata (sezione 15.2).
  La pagina dice in modo esplicito che l'email è solo il nome con cui si accede ad Arenile su quel PC: resta nel database locale, non viene inviata a Coste360 né ad altri e può essere anche un indirizzo che non riceve posta.
- Password dimenticata (ADR 0031): *Password dimenticata?* nella pagina di accesso (solo dal PC dell'installazione, mai dalla rete locale) e *Reimposta password…* nel menu dell'app aprono nella finestra dell'app una pagina con un collegamento monouso valido 15 minuti. Il gestore sceglie l'utente e la nuova password; il secondo fattore di quell'utente viene disattivato, le sue sessioni chiuse e l'operazione registrata nel registro delle attività, poi l'utente è collegato. Non serve un secondo fattore: chi usa il PC ha già database, backup e chiave.
- Configurazione dal pannello (ADR 0031): l'edizione desktop non legge le variabili d'ambiente del sistema. Le voci utili sul PC si impostano in *Impostazioni dell'app desktop → Configurazione*: posta in uscita (server SMTP, porta, sicurezza, utente, password, mittente, con *Invia email di prova*) e opzioni avanzate (`ARENILE_LOG_LEVEL`, `ARENILE_REQUIRE_TOTP_FOR_OWNERS`, `ARENILE_WEBHOOKS_ALLOW_PRIVATE`, `ARENILE_WEBHOOK_ATTEMPT_RETENTION_DAYS`, `ARENILE_SESSION_IDLE_TIMEOUT` come *Uscita automatica dopo inattività*). I valori stanno in `desktop-config.json` nella cartella dati, la password SMTP cifrata con la chiave dell'installazione; salvare riavvia il server interno. Indirizzo, cartella dati, chiave, edizione e telemetria restano fissi.
- `ARENILE_SECRET_KEY` generata al primo avvio e salvata nel portachiavi del sistema operativo (fallback: file nella cartella dati con permessi ristretti). `ARENILE_BASE_URL` non è richiesto.
- Backup automatico giornaliero e alla chiusura, con retention configurabile, su una cartella a scelta (anche una chiavetta USB). Ripristino dal menu.
- Aggiornamenti: controllo della nuova versione **acceso di default** e disattivabile dalle impostazioni (ADR 0025): una volta al giorno legge un file pubblico di Coste360 con l'ultima versione; la richiesta porta solo versione, edizione e sistema operativo nell'User-Agent (nessun identificativo, nessun dato del lido) e non è telemetria (`ARENILE_TELEMETRY` resta `false`). Il pannello mostra un avviso chiudibile con il link per scaricare la nuova versione; un controllo fallito non è mai un errore.

**Limiti voluti**
- **Niente prenotazione online:** senza un server raggiungibile da internet la pagina pubblica e il widget non hanno senso. In modalità desktop la sezione "Pagina pubblica" del pannello spiega come passare a un'istanza online.
- **Niente sincronizzazione con un'istanza online.** Un modello ibrido richiederebbe la risoluzione dei conflitti e metterebbe in discussione la garanzia contro le doppie prenotazioni (sezione 7, ADR 0003). È escluso.
- Pagamenti: solo driver `manual`.

**Passaggio a un'istanza online:** il backup del desktop è lo stesso database SQLite dell'edizione server. `arenile restore --in FILE` su una VPS porta tutto online senza conversioni; da lì si attiva la pagina pubblica.

**Modalità rete locale (M6):** il gestore può esporre il server desktop sulla Wi-Fi del lido, così altri PC, tablet e telefoni dello staff lavorano sullo stesso archivio dal browser (e, da M7, dall'app mobile) senza internet. Esiste un solo server, quindi le garanzie contro le doppie prenotazioni restano quelle della sezione 7. Si attiva esplicitamente dal menu e usa TLS con un certificato autogenerato. Le postazioni sono abbinate tramite un QR code che contiene indirizzo, impronta del certificato e codice monouso (sezione 29.2); i browser lo usano per raggiungere il pannello, l'app per ottenere il token del dispositivo. Il menu mostra l'indirizzo locale e il QR code. Le connessioni dall'esterno della rete locale sono rifiutate.

**Modalità remota (client di un'istanza online o privata)**

Al primo avvio, e in seguito dalle impostazioni, il gestore sceglie tra **Locale** (quanto descritto sopra) e **Remota**. In modalità remota l'app non avvia il server interno: si collega a un'istanza Arenile esistente (VPS, server privato, anche raggiungibile solo via VPN) e mostra il pannello di quell'istanza.

- Collegamento con lo stesso meccanismo dell'app mobile: QR code o codice di abbinamento dal pannello, **token per dispositivo** revocabile (sezione 29.2). Nessun cookie di terze parti, nessun dato verso Coste360.
- Finestra dedicata, avvio automatico, modalità *kiosk* per il PC della cassa.
- **Ponte verso le periferiche locali:** stampante delle ricevute, lettore QR e registratore telematico collegati in USB o in rete locale, che un server remoto non può raggiungere. L'app espone all'istanza un canale autenticato verso il `FiscalDriver` locale (sezione 14.2), così l'emissione dei documenti avviene sul dispositivo della cassa anche quando il server è online.
- Funzionamento offline con le regole del pannello (sezione 21.2): consultazione in cache, check-in, note e incassi in contanti in coda; creazione e spostamento di prenotazioni solo con la connessione.
- Le due modalità sono **alternative, non sincronizzate**: il passaggio da Locale a Remota avviene con backup, `arenile restore` sul server e cambio di modalità nell'app.

**Architettura e build**
- Stesso repository e stesso modulo Go: il launcher è `cmd/arenile-desktop` e importa i package `internal/` del core (che Go non consente di importare da un altro modulo). Il core resta senza CGO; solo il launcher può usare CGO per l'icona nella barra di sistema, ed è compilato sui runner nativi di ciascun sistema operativo.
- Release con lo stesso tag dell'edizione server: binari firmati (Authenticode su Windows; Developer ID e notarizzazione Apple su macOS).
- Distribuzione: i pacchetti pronti si scaricano dal portale Coste360, previo login, da una pagina dedicata ai download per Windows, macOS e Linux. Non sono pubblicati come asset su GitHub: il repository contiene il codice e le istruzioni per compilarlo.
- Il pannello rileva la modalità desktop da un flag esposto dall'API (nessun fork del frontend).

### 29.2 App mobile (si collega a un'istanza Arenile)

**Obiettivo:** un'unica app pubblicata da Coste360 su App Store e Google Play, che ogni gestore collega alla **propria** istanza Arenile, sul modello di Matomo, Nextcloud o Home Assistant. È pensata per lo staff in spiaggia e per il gestore in movimento.

**Collegamento e autenticazione**
- L'app non ha un server predefinito: l'utente scansiona un QR code generato dal pannello (*Configurazione → Dispositivi*) oppure inserisce l'indirizzo dell'istanza e fa login.
- Il QR contiene indirizzo dell'istanza e codice di abbinamento monouso a breve scadenza; l'app lo scambia con un **token per dispositivo** legato all'utente, con i permessi del suo ruolo (sezione 16).
- I token per dispositivo sono elencati e revocabili dal pannello (nome del dispositivo, ultimo utilizzo). Niente cookie: autenticazione con header `Authorization`, quindi nessun requisito CORS né CSRF per l'app.
- L'istanza può essere una VPS del gestore, un hosting gestito, oppure l'edizione desktop in modalità rete locale (29.1).
- **Stabilimento dimostrativo:** un'istanza demo di Coste360 (`ARENILE_DEMO_PAIRING_USER` e `ARENILE_DEMO_PAIRING_ESTABLISHMENT`, sezione 24.4) espone `POST /api/device/v1/demo-pairing`, che restituisce un codice di abbinamento nuovo per l'utente dimostrativo, senza login e con un limite per rete del client (5 all'ora) e uno globale (300 all'ora). Il pulsante "Prova la demo" dell'app lo scambia subito con il token, così chi scarica l'app la prova senza avere un server. È l'unica eccezione al "nessun server predefinito": parte solo da una scelta esplicita della persona. Il dispositivo ha il ruolo dell'utente dimostrativo, che il server accetta solo se è cassiere, staff di spiaggia o sola lettura. Sulle istanze normali l'endpoint risponde sempre `404`.

**Privacy first**
- L'app parla solo con l'istanza del gestore: nessun dato passa da Coste360, nessuna telemetria, nessun SDK di analisi o pubblicità.
- Notifiche push: **non fanno parte di questa edizione**. L'app aggiorna i dati all'apertura e l'istanza non contatta alcun server centrale. Un'eventuale futura edizione a pagamento potrà offrirle.

**Funzioni (prima versione)**
- Vista operativa della mappa del giorno con colori per stato (sezione 11.3) e ricerca.
- Check-in con scansione del QR della prenotazione, incasso rapido in contanti, rilascio giorno degli abbonati, note.
- Funzionamento offline con le stesse regole del pannello (sezione 21.2): consultazione in cache, check-in, note e incassi in contanti messi in coda con chiavi di idempotenza; creazione e spostamento di prenotazioni solo online. Anche i rilasci degli abbonati, i blocchi delle postazioni e gli ingressi al varco accettano `Idempotency-Key`: una ripetizione con la stessa chiave, entro 24 ore e per lo stesso utente, restituisce la risposta originale senza ripetere l'effetto.

**Contratto e compatibilità**
- Repository separato (`coste360/arenile-mobile`, Expo + React Native + TypeScript): ciclo di rilascio legato agli store, toolchain diversa.
- Il client API è generato da `api/openapi.yaml`, pubblicato come asset di ogni release del core. L'app non importa codice del pannello.
- Il server espone versione e capacità (`GET /api/admin/v1/meta`); l'app dichiara la versione minima di Arenile supportata e mostra un messaggio chiaro se l'istanza è troppo vecchia.
- Per la revisione degli store si usa la demo pubblica azzerata ogni notte (sezione 26).
- Licenza dell'app: BSL 1.1 come il core (con conversione in AGPL-3.0 dopo 3 anni), salvo diversa decisione di Coste360 prima della pubblicazione (ad esempio proprietaria, consentito dal CLA).
