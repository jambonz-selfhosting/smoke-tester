# smoke-tester — Coverage Matrix

> Living document. This is the canonical answer to *"what does the release gate cover, and what's still TODO?"* Every PR that adds a test updates the relevant row. Every new jambonz release prompts a review of the inventory (new resources, new verbs, new hooks) before the release is tagged.

## How this document works

- **Tier 1 → Tier 7** organises work from broad-but-shallow to narrow-but-deep.
- Each row has two statuses: **Feature** (does the harness exercise it?) and **Contract** (do we validate its JSON Schema? see [ADR-0015](adr/0015-contract-testing.md)).
- Test files are split per [ADR-0017](adr/0017-suite-and-detail-test-split.md): a row's `<feature>_test.go` tests run in `make test-report`, its `<feature>_detail_test.go` tests only in `make full`. A ☑ means the feature is covered by `make full`.
- Status values: ☐ not started · ◐ partial · ☑ done · ⊘ deliberately out of scope for v1.
- **Schema source** indicates where the JSON Schema comes from: `fern` (authoritative, in `jambonz-fern-config`), `local` (hand-rolled in `smoke-tester/schemas/`, with `TODO: upstream` marker), or `missing` (gap; blocks the row from contract ☑).

## Implementation order (tiers)

Tiers are **stages of the build**, not a priority ranking. Each tier fully lands (feature + contract for every row in the tier) before the next one starts. This keeps the harness useful at every checkpoint — even after Tier 1 it's a valid REST-CRUD release gate.

| Tier | Scope | Status |
|---|---|---|
| **1** | REST platform CRUD — every resource: create with minimal fields, GET, DELETE. Auth, pagination shape, error shape validated. No SIP. | ◐ — 12 tests green, core 10 resource types covered. SpeechCredentials, LcrRoutes+CarrierSetEntries, GoogleCustomVoices deferred to Tier 2. |
| **2** | REST depth — PUT/update on everything that supports it. Bulk creates (Lcrs etc.). Read-only endpoints. Error cases (422 in-use, 404). | ◐ — 8 new tests: PUTs (Applications, VoipCarriers, Accounts), read-only (RecentCalls, Alerts, WebhookSecret, RegisteredSipUsers), errors (404, cascade-observed-on-delete). LcrRoutes/CarrierSetEntries, TtsCache/Synthesize, SipRealms, AppEnv, PhoneNumber PUT, SipGateway PUT deferred. |
| **3** | Core call-flow verbs — `say`, `play`, `pause`, `gather` (digits + speech), `dial` (simring + answerOnBridge + actionHook), `hangup`, `answer`, `redirect`, `tag`. One call per verb. | ☐ |
| **4** | Advanced verbs — `transcribe`, `listen`, `conference`, `enqueue`/`dequeue`/`leave`, `dtmf`, `config`, `dub`, `alert`, `message`, `sip:refer`, `sip:request`, `sip:decline`. | ☐ |
| **5** | AI verbs — `llm`, `lex`, `dialogflow`, `rasa`. Gated by vendor credentials; skipped with reason when creds absent. | ☐ |
| **6** | Call-control PUT matrix — redirect, whisper, mute, hold, listen-status, record start/stop/pause/resume, DTMF inject, SIP in-dialog request, conference-participant ops. | ☐ |
| **7** | WebSocket API — alternative to webhooks + `PUT /Calls/{sid}`. Separate test package. | ☐ |

**Out of v1:** SMPP gateways, SIPREC external server, recording + pcap media download, SP-scoped admin ops beyond CRUD, WebRTC/client-SDK auth flow, Signup/Lookup/Prompts/Password-settings (no YAML schema, no high-customer-impact stability risk for v1).

---

## Tier 1 — REST platform CRUD

Spec source: `fern/apis/platform/platform.yaml`. Every response body is contract-validated against the referenced schema in `platform.yaml`.

| # | Resource | Path | Feature | Contract | Schema source | Notes |
|---|---|---|---|---|---|---|
| 1.1 | Accounts | `/Accounts` | ☑ | ☑ | local | 2 tests: SP-scope CRUD + account-scope self-read. |
| 1.2 | Applications | `/Applications` | ☑ | ☑ | local | Full CRUD. |
| 1.3 | PhoneNumbers | `/PhoneNumbers` | ☑ | ☑ | local | Full CRUD. Depends on VoipCarrier. **Drift**: number is normalised (leading `+` stripped). |
| 1.4 | VoipCarriers | `/VoipCarriers` | ☑ | ☑ | local | Full CRUD. **Drift**: `register_status` returns object, not string. |
| 1.5 | SipGateways | `/SipGateways` | ☑ | ☑ | local | Full CRUD. Depends on VoipCarrier. **Drift**: `inbound`/`outbound` return integers, not booleans. |
| 1.6 | Users | `/Users` | ⊘ | ⊘ | — | POST returns 204 with no body — no SID to capture. Revisit in Tier 2 via `/Users/me`. |
| 1.7 | Clients (SIP) | `/Clients` | ⊘ | ⊘ | — | Not in swagger. Covered via SIP REGISTER in Tier 3 client mode instead. |
| 1.8 | ApiKeys | `/ApiKeys` | ☑ | ☑ | local | Create+delete. One-time token captured. |
| 1.9 | MsTeamsTenants | `/MicrosoftTeamsTenants` | ☑ | ☑ | local | Create+list+delete. **Drift**: swagger required field is `account` — typo for `account_sid`. |
| 1.10 | SpeechCredentials (Account-scope) | `/Accounts/{sid}/SpeechCredentials` | ⊘ | ⊘ | — | Deferred to Tier 2 — needs real vendor creds to exercise the create path cleanly (jambonz validates on create). |
| 1.11 | Lcrs | `/Lcrs` | ☑ | ☑ | local | Create+get+list+delete. **Drift**: server rejects `description` field despite swagger adjacency. |
| 1.12 | LcrRoutes | `/LcrRoutes` | ⊘ | ⊘ | — | Deferred to Tier 2 — swagger/live mismatch on lcr_sid location (body vs query); use `/Lcrs/{sid}/Routes` compound endpoint instead. |
| 1.13 | LcrCarrierSetEntries | `/LcrCarrierSetEntries` | ⊘ | ⊘ | — | Deferred to Tier 2 with LcrRoutes. |
| 1.14 | GoogleCustomVoices | `/GoogleCustomVoices` | ⊘ | ⊘ | — | Deferred to Tier 2 — depends on SpeechCredentials. |
| 1.15 | ServiceProviders | `/ServiceProviders` | ☑ | ☑ | local | Read-only (list + get). Creating/deleting real SPs on a shared cluster is destructive. |
| 1.16 | Webhooks (fetch-only) | `/Webhooks/{sid}` | ⊘ | ⊘ | — | Webhooks are embedded in parent resources; not useful as standalone CRUD. |
| 1.17 | Sbcs | `/Sbcs` | ☑ | ☑ | local | Read-only probe. |
| 1.18 | Availability | `/Availability` | ☑ | ☑ | local | Read-only probe. |

### Tier 1 cross-cutting

- **Auth**: `Authorization: Bearer <token>` header validated on every request.
- **Base URL**: `{JAMBONZ_API_URL}/v1` (env-configured).
- **Error shape**: `{msg: string}` — validated on every 4xx/5xx.
- **`it-<runID>-` prefix**: enforced by `provision.Managed(t, ...)` helper, asserted in `provision` unit tests.
- **Orphan sweep**: `TestMain` deletes any `it-*` resource older than `ORPHAN_TTL_HOURS` (default 2) across every resource in this tier.

---

## Tier 2 — REST depth

| # | Area | Path | Feature | Contract | Schema source | Notes |
|---|---|---|---|---|---|---|
| 2.1 | PUT — Application, VoipCarrier, Account | (per-resource) | ☑ | ☑ | local | Uses dedicated `*Update` structs (no primary-key in body). **Drift**: PUT rejects immutable primary-key fields with 400. |
| 2.1b | PUT — PhoneNumber, SipGateway | — | ⊘ | ⊘ | — | Deferred — same pattern; lower release-gate value. |
| 2.2 | Bulk create edges | `/LcrRoutes`, `/LcrCarrierSetEntries`, `/GoogleCustomVoices` | ⊘ | ⊘ | — | Deferred (from Tier 1 too). Swagger/live mismatch on LcrRoutes POST needs investigation of `/Lcrs/{sid}/Routes`. |
| 2.3 | RecentCalls | `/Accounts/{sid}/RecentCalls` | ☑ | ☑ | local | Paginated. **Drift**: `total`/`page`/`batch` come back as strings not integers; `batch` may be omitted. Handled via `IntField` + relaxed schema. |
| 2.4 | Alerts | `/Accounts/{sid}/Alerts` | ☑ | ☑ | local | Paginated, same envelope as RecentCalls. |
| 2.5 | Sbcs | `/Sbcs` | ☑ | ☑ | local | Done in Tier 1 (trivial GET). |
| 2.6 | Availability | `/Availability` | ☑ | ☑ | local | Done in Tier 1. |
| 2.7 | RegisteredSipUsers | `/Accounts/{sid}/RegisteredSipUsers` | ☑ | ☑ | local | Array of strings. Cross-ref Tier 3 Client-mode once UAs register. |
| 2.8 | TtsCache/Synthesize | `/Accounts/{sid}/TtsCache/Synthesize` | ⊘ | ⊘ | — | Deferred — requires real SpeechCredential. Tier 3 dependency. |
| 2.9 | WebhookSecret | `/Accounts/{sid}/WebhookSecret` | ☑ | ☑ | local | Get-only covered. Regenerate deferred (mutates live secret). |
| 2.10 | SipRealms | `/Accounts/{sid}/SipRealms/{realm}` | ⊘ | ⊘ | — | Deferred. Low priority; not a release-gate signal. |
| 2.11 | AppEnv | `/AppEnv?url=...` | ⊘ | ⊘ | — | Deferred. |
| 2.12 | Error cases | (cross-cutting) | ☑ | ☑ | local | 404 on bogus SID; delete-in-use observes cluster cascade policy (finding: jambonz.me cascades accounts). |
| 2.13 | Support audio capture opt-out | `/Accounts` `disable_media_capture`, `/ServiceProviders/{sid}` `support_audio_capture_policy` | ☑ | ☑ | local | Account default 0, SP policy default per_account, SP + account scope writes, derived read-only `service_provider_audio_capture_policy`, 400 on bad values. SIP side: `TestMediaCapture_NoRecordHeader` (6 policy × account cases) and `TestMediaCapture_Responses` (1xx/2xx/4xx/5xx each direction) assert `X-VoipMonitor-norecord`. |
| 2.14 | Authorization-level write guards | `/ServiceProviders/{sid}`, `/Accounts`, `/Accounts/{sid}`, `/VoipCarriers`, `/ServiceProviders/{sid}/VoipCarriers`, `/Accounts/{sid}/VoipCarriers` | ☑ | ☑ | local (`common/general_error.json`) | `authz_test.go`, commercial clusters only (skips when the operator columns are absent). SP scope gets 403 on its SP's operator columns (re-sending current values, so an unguarded cluster is left intact) and on unknown keys. SP and account scope get 403 on operator-only account fields on PUT and POST, and 400 on non-canonical keys (`PLAN_TYPE`, `accounts.x`, `SERVICE_PROVIDER_SID`, `__proto__`). Carriers: another account's carrier and an SP-level carrier are refused to account scope, `is_managed`/`supplier_sid` are 403, `IS_MANAGED` is 400. Cross-SP writes need a second SP, so they are covered only by api-server's own tests. |

---

## Tier 3 — Core call-flow verbs

Each row is: place a call that triggers the verb, assert webhook events + audio/DTMF where applicable, and contract-validate the verb JSON we emit + the webhook payloads we receive.

| # | Verb | Hooks involved | Feature | Contract | Schema source | Notes |
|---|---|---|---|---|---|---|
| 3.1 | `say` | `call_hook`, `call_status_hook` | ☑ | ☐ | fern (verbs.yaml) | 6 tests covering basic, SSML, long, array, loop, synthesizer-override. ElevenLabs (`elevenlabs_tts_test.go`, needs `ELEVENLABS_API_KEY`): streaming `eleven_v3`, `eleven_v3_conversational`, `eleven_v4` and `eleven_v4_turbo` over Text to Dialogue with an audio tag that must not be read aloud; one-shot (HTTP) say on `eleven_v4_turbo`, `eleven_v4` and `eleven_v3`; `eleven_flash_v2_5` as the stream-input regression. KugelAudio (`kugelaudio_tts_test.go`, needs `KUGELAUDIO_API_KEY`): credential test, one-shot and streaming say, two streaming says on one socket, de-DE streaming. AssemblyAI (`assemblyai_tts_test.go`, needs `ASSEMBLYAI_API_KEY`): credential test, one-shot and streaming say, two streaming says on one socket, de-DE streaming, every HTTP and websocket option (EU region, speed, inactivity_timeout, extend_biometric_consent). Speechify (`speechify_tts_test.go`, needs `SPEECHIFY_API_KEY`): credential test, one-shot say, cached replay, model override, normalization options, de-DE one-shot; no TTS streaming (one-shot say only). Svara (`svara_tts_test.go`, needs `SVARA_API_KEY`): HTTP leg — credential test, one-shot say, cached replay, speed option, every say option (sampling, normalize, chunking), Hindi one-shot; WebSocket leg — streaming say, eager mode with sampling, two streaming turns on one socket, multi-sentence streaming say, Hindi streaming. Giggy (`giggy_tts_test.go`, needs `GIGGY_API_KEY`): credential test, one-shot say, cached replay, speed/seed options; no TTS streaming (one-shot say only). Mistral Voxtral 3 (`mistral_test.go`, needs `MISTRAL_API_KEY`; one credential for STT and TTS): credential test (STT + TTS), one-shot say, realtime model + expressiveness + emotion tag, French voice (no TTS streaming); STT gather (default, every option, long streaming delay, es-ES), transcribe with interims, diarized transcribe, agent echo on Voxtral turn detection. Paxa Labs (`paxa_test.go`, needs `PAXA_API_KEY`; one credential for STT and TTS): credential test (STT + TTS), one-shot say, speed + language options, flash-v1 model override, th-TH one-shot; streaming say, streaming speed + language, two streaming turns, multi-sentence streaming say, th-TH streaming, agent barge-in; STT gather (default, model + hints + style/convention/timestamps), transcribe, agent echo on Paxa turn detection (with and without Paxa TTS). Sarvam AI (`sarvam_test.go`, needs `SARVAM_API_KEY`; one credential for STT and TTS): credential test (STT + TTS), one-shot say, every HTTP option, hi-IN one-shot; streaming say, WS buffering options, two streaming turns, multi-sentence streaming say, hi-IN streaming, agent barge-in (socket redial) plus a turn after 65s idle; STT gather (en-US mapped to en-IN, every realtime option, saaras:v4 keyterms from hints, auto language), transcribe with partials, agent echo on the agent's own turn detection (with and without Sarvam TTS). Smallest AI (`smallestai_test.go`, needs `SMALLESTAI_API_KEY`; one credential for STT and TTS): credential test (STT + TTS), one-shot Lightning say, every HTTP option, hi-IN one-shot; streaming say, WS buffering options, two streaming turns (socket per turn), multi-sentence streaming say, hi-IN streaming, agent barge-in plus a turn after 65s idle; Pulse gather (en-US mapped to en, every query option + keywords, hints with boost, pulse-2, language any), transcribe with interims, agent echo on the agent's own turn detection (with and without Smallest AI TTS). Azure OpenAI (`azureopenai_test.go`, needs `AZUREOPENAI_API_KEY` and `AZUREOPENAI_API_URI`; one credential for STT and TTS): credential test (STT + TTS), one-shot say, speed + instructions + model_id, de-DE one-shot (no TTS streaming); realtime gather (default gpt-live-transcribe, every live option, hints as keywords, language any), transcribe with interims, agent echo. Gnani (`gnani_test.go`, needs `GNANI_API_KEY`; one credential for STT and TTS): credential test (STT + TTS), one-shot say, model + language + speed, timbre-v3.0 voice with named speed, hi-IN one-shot (no TTS streaming); finals-only gather (en-US sent as en-IN, every prisma-v2.5 header option, prisma-v3.0 keyterms + speaker names, hints as bias list / keyterms, language any as indic-auto), transcribe (no partials), agent echo on Gnani turn detection. Meta Muse Voice Transcribe (`meta_test.go`, needs `META_API_KEY`; STT only): STT credential test (real audio to a final); gather (default en-US as languageBias English, every option — mode, partialMode, emitAudioProgress, keywords + hints, languageBias, sessionId — es-ES mapped to Spanish, language any as auto-detect), transcribe with interims, DELTA partials, diarization mode, agent echo on Meta turn detection. MiniMax (`minimax_test.go`, needs `MINIMAX_API_KEY`; TTS only): credential test, one-shot say, cached replay, speech-2.8-hd model override, every option (voice_setting, language_boost, text_normalization_mode, voice_modify, pronunciation_dict, timbre_weights), zh-CN one-shot; streaming say, streaming every option incl. english_normalization + continuous_sound, two streaming turns on one socket, multi-sentence streaming say, zh-CN streaming, agent barge-in (task_cancel) plus a turn after 130s idle (keepalive). Neuphonic (`neuphonic_test.go`, needs `NEUPHONIC_API_KEY`; TTS only): credential test, one-shot say (SSE), cached replay, speed + temperature, raw language option, es-ES with ipa_key; streaming say, streaming every option incl. timestamps, two streaming turns (socket per turn), multi-sentence streaming say, de-DE streaming, agent barge-in (socket redial) plus a turn after 65s idle. Camb.ai (`camb_test.go`, needs `CAMB_API_KEY`; TTS only): credential test, one-shot say (mars-flash), cached replay, mars-pro override, every HTTP option, mars-instruct with user_instructions, de-DE one-shot; streaming say, streaming every option incl. idle_timeout + word_timestamps, two streaming turns (socket per turn), multi-sentence streaming say, de-DE streaming, agent barge-in (socket redial on clear). Async (`asyncai_test.go`, needs `ASYNCAI_API_KEY`; TTS only): credential test, one-shot say (flash v1.5), cached replay, flash v1.0 override with speed_control + stability, pro v1.0 override, raw language option, es-ES one-shot; streaming say, streaming every option, two streaming turns (context rotation), multi-sentence streaming say, es-ES streaming, agent barge-in (closeContext + context rotation). Respeecher (`respeecher_test.go`, needs `RESPEECHER_API_KEY`; TTS only, run `-parallel 1` on a trial key): credential test, one-shot say (en-rt via /tts/bytes), cached replay, every sampling option, model_id override, uk-UA one-shot (ua-rt); streaming say, streaming every sampling option, two streaming turns (context rotation), multi-sentence streaming say, uk-UA streaming, agent barge-in (cancel + fresh context). Bland AI (`bland_test.go`, needs `BLAND_API_KEY`; TTS only, never parallel on the 1-slot default org): credential test, one-shot say (Karen, raw pcm over /v2/tts), cached replay, expressiveness + stability, Matthew voice; streaming say, streaming expressiveness + stability, two streaming turns (context rotation), multi-sentence streaming say, agent barge-in (cancel + fresh context). Simplismart (`simplismart_test.go`, needs `SIMPLISMART_API_KEY`; TTS only, one-shot say, no streaming): credential test, one-shot say (Orpheus, tara), cached replay, every Orpheus sampling option, api_uri host override, Veena model override, hi-IN one-shot (Veena by language). Spitch (`spitch_tts_test.go`, needs `SPITCH_API_KEY`; TTS only, one-shot say, no streaming, raw pcm_s16le 24 kHz): credential test, one-shot say (lina), cached replay, speed option, api_uri host override, yo-NG one-shot (language sent as yo), Nigerian Pidgin (language omitted). Phonic (`phonic_tts_test.go`, needs `PHONIC_API_KEY`; TTS only, one-shot say via /v1/tts/stream, no streaming, raw pcm 24 kHz): credential test, one-shot say (sabrina), cached replay, speed + model_id, api_uri host override, de-DE one-shot (languages [de]), unsupported language omitted. Kokoro (`kokoro_tts_test.go`, needs `KOKORO_API_URI`, `KOKORO_API_KEY` optional; self-hosted Kokoro-FastAPI, TTS only, one-shot say, no streaming, raw pcm 24 kHz): credential test, one-shot say (af_heart, en-US not sent as lang_code), cached replay, every body option (lang_code, speed, volume_multiplier, normalization_options), tts-1 model alias with a mixed voice, api_uri with trailing /v1 stripped, es-ES one-shot (ef_dora). Vakyam (`vakyam_tts_test.go`, needs `VAKYAM_API_KEY`; TTS only, one-shot say via /v1/tts/stream, no streaming, raw pcm 24 kHz, never parallel on the 1-slot free plan): credential test, one-shot say (Archana, en-US sent as en-IN), cached replay, speed + language + model_id, api_uri host override, hi-IN one-shot. Groq (`groq_tts_test.go`, needs `GROQ_API_KEY`; TTS only, Orpheus one-shot say via /openai/v1/audio/speech, no streaming, wav header stripped): credential test, one-shot say (autumn, english model by language), cached replay, speed + sample_rate + model_id, api_uri host override, 200-char split of a long sentence, ar-SA one-shot (arabic-saudi model by language). Hume (`hume_tts_test.go`, needs `HUME_API_KEY`; TTS only, Octave over the /v0/tts/stream/input socket and HTTP say via /v0/tts/stream/file; docs delisted, product status unverified): credential test, one-shot say (Ava Song), cached replay, description + speed + trailing_silence + temperature + split_utterances, Octave 2 via model_id, api_uri host override, non-English language ignored; streaming say, streaming options with instant_mode, two streaming turns (voice resent after flush), multi-sentence streaming say, agent barge-in (socket redialed) plus a turn after 30s idle. Inworld STT (`inworld_test.go`, needs `INWORLD_API_KEY`; STT-only credential with no model_id): credential test (STT, real audio), gather (default, every inworldOptions field + model + hints, language any), transcribe with interims, agent echo on Inworld turn detection. Speechmatics TTS (`speechmatics_tts_test.go`, reuses `SPEECHMATICS_API_KEY`; TTS-only credential with no speechmatics_stt_uri, preview /generate one-shot say at pcm_16000, no streaming): credential test, one-shot say (sarah), cached replay, en-US voice megan, api_uri + sm_app, non-English language ignored. Soniox TTS (`soniox_test.go`, needs `SONIOX_API_KEY`; one credential for the existing STT and new TTS, tts-rt-v2): credential test (STT + TTS), one-shot say (Adrian, en-US sent as en), speed + reduce_silence + client_reference_id with es-ES sent as es (Lucia); streaming say, two streaming turns (new stream id per turn on one socket). |
| 3.2 | `play` | `call_hook`, `call_status_hook`, `actionHook` | ☑ | ☐ | fern (verbs.yaml) + local (actionHook) | Basic, loop, array-of-urls. `actionHook` payload fields deferred. |
| 3.3 | `pause` | `call_hook` | ☑ | ☐ | local | 1s + 3s variants; duration window + RMS silence assertion. |
| 3.4 | `gather` | `call_hook`, `actionHook` | ☑ | ☐ | local | `numDigits=4 input=[digits]` → DTMF via hand-rolled RFC 2833. AssemblyAI STT (`assemblyai_stt_test.go`, needs `ASSEMBLYAI_API_KEY`): `assemblyAiOptions.speechModel` overrides the credential model for 3.7 Realtime Agent, 3.7 Realtime, universal-3-6-pro and u3-rt-pro (credential holds an invalid model); credential `speech_model` used without an override (invalid one rejected by AssemblyAI); every `assemblyAiOptions` field accepted on 3.7 Realtime Agent; es-ES with `languageDetection` reports `languages` ["es"]. |
| 3.5 | `dial` | `call_hook`, `call_status_hook`, `dial.actionHook`, optional `dial.confirmHook`, optional `dial.dtmfHook` | ☑ | ☐ | local | Two UASes on separate ports. Callee streams reference WAV, caller records, Deepgram confirms content — proves real media bridge. `TestVerb_Dial_SimultaneousAnswer`: two targets answer in the same instant, so the loser must get a BYE and no leg may outlive the caller. |
| 3.6 | `hangup` | `call_status_hook` | ☑ | ☐ | fern | Basic + WithHeaders asserting X-Custom-A/B on received BYE. |
| 3.7 | `answer` | `call_hook` | ☑ | ☐ | local | `answer + pause + hangup` flow; 200 OK in call.Sent(). |
| 3.8 | `redirect` | `actionHook` → fetched-URL returns new verbs | ☑ | ☐ | local | Second webhook fetch observed at `/action/redirect`. |
| 3.9 | `tag` | (all subsequent webhooks) | ☑ | ☐ | local | `customerData` carries tag data. Drift: `tag` REPLACES customerData, does not merge. |

### Tier 3 cross-cutting

- Every test registers a per-test verb script in the webhook server keyed by `X-Test-Id`.
- Every outbound INVITE carries `X-Test-Id`.
- Silence-on-answer default (ADR-0014) is verified as a cross-cutting test.

---

## Tier 4 — Advanced verbs

| # | Verb | Hooks involved | Feature | Contract | Schema source | Notes |
|---|---|---|---|---|---|---|
| 4.1 | `transcribe` | `transcriptionHook` | ☑ | ☐ | local | Google STT; hook payload asserted via pinned Deepgram truth. Saidwire (`saidwire_stt_test.go`, needs `SAIDWIRE_API_KEY`): credential test; gather default, every `saidwireOptions` field (endpointing 500, utteranceEndMs, vadEvents, punctuate, smartFormatting) with interims, credential `api_uri` (explicit host transcribes, unreachable does not); transcribe with interims asserted; agent echo on saidwire STT (endpointing 500). AssemblyAI (`assemblyai_stt_test.go`): transcribe on 3.7 Realtime. |
| 4.2 | `listen` | `actionHook`, WSS stream | ☑ | ☐ | local | WS endpoint in webhook.Server captures binary audio + opening metadata. `mark` feature covered (`TestVerb_Listen_Mark_{Playout,Cleared}`): bidirectional streaming audio (`bidirectionalAudio.streaming`) + `{type:mark}` command → asserts `{type:mark,event:playout}` returns once the marked audio reaches the caller (verified via caller-leg recording RMS) and `{type:mark,event:cleared}` returns when `killAudio` discards buffered audio. Protocol is mod_audio_fork-side (lws_glue.cpp), not feature-server JS. |
| 4.3 | `conference` | `waitHook`, `enterHook` | ☑ | ☐ | local | Two legs join same room; speaker streams WAV, listener records through mix. |
| 4.4 | `enqueue` | `waitHook`, `actionHook` | ☑ | ☐ | local | Paired with dequeue; audio passes through queue bridge. |
| 4.5 | `dequeue` | `actionHook` | ☑ | ☐ | local | Dequeues waiting enqueuer, bridges + Deepgram-verified audio. |
| 4.6 | `leave` | (none) | ☑ | ☐ | local | Via waitHook returning `[leave]`; asserts post-enqueue verb runs. |
| 4.7 | `dtmf` | (none) | ☑ | ☐ | local | Outgoing RFC 2833. Single/Multi/Symbols. |
| 4.8 | `config` | (none) | ☑ | ☐ | local | Session synthesizer override proven by subsequent `say` without inline synth. `noiseIsolation` vendor `kugelaudio` (Clarity, needs `KUGELAUDIO_API_KEY`): `TestVerb_NoiseIsolation_Kugelaudio_Listen` sends the same noisy prompt on a control call and a Clarity call (credential by label), both forked with `listen`; in the prompt's noise-only lead the Clarity fork must keep <= 50% of frames above half the noise RMS (control >= 90%), and the speech must still transcribe. `TestVerb_NoiseIsolation_Kugelaudio_TtsOnlyCredentialIgnored`: a credential without `use_for_noise_isolation` must not start Clarity. `noiseIsolation` vendor `aicoustics` (license on the media server, needs `AICOUSTICS_ENABLED=true`): `TestVerb_NoiseIsolation_Aicoustics_Listen` (default model cuts the noise-only lead RMS by >= 10% vs control, speech still transcribes, a later call still works); `TestVerb_NoiseIsolation_Aicoustics_Model16k` (`model: quail-s-16khz.aicmodel` keeps <= 50% of lead frames loud, speech kept). |
| 4.9 | `dub` | `actionHook` | ☑ | ☐ | local | `addTrack + playOnTrack` delivers audio to us. |
| 4.10 | `alert` | (none) | ⊘ | ☐ | local | Requires UAC origination — jambonz-is-callee flow. Deferred. |
| 4.11 | `message` | `actionHook` | ☑ (skip) | ☐ | local | Verb flow authored; runs only with MESSAGE_CARRIER_TEST_{TO,FROM} env set. |
| 4.12 | `sip:refer` | `actionHook`, `eventHook` | ☑ | ☐ | local | Asserts REFER arrives at UAS with correct Refer-To. |
| 4.13 | `sip:request` | `actionHook` | ☑ | ☐ | local | Asserts INFO arrives with custom body + X-Test header. |
| 4.14 | `sip:decline` | `call_status_hook` | ⊘ | ☐ | local | Requires UAC origination — same as `alert`. Deferred. |
| 4.15 | `amd` (on `dial`) | `amd.actionHook` | ☑ | ☑ | `@jambonz/schema` (`callbacks/amd`) | AMD runs on the dialed leg; media server is **mediajam** (Go). **All four green on jambonz.me:** `TestVerb_Dial_AMD_HumanDetected` (`amd_human_detected`, reason "short greeting", +`amd_stopped`), `_MachineDetected` (`amd_machine_detected` reason "long greeting", +`amd_machine_stopped_speaking`), `_NoSpeechDetected` (`amd_no_speech_detected`+`amd_stopped`), `_DecisionTimeout` (`amd_decision_timeout`+`amd_stopped`, forced by `noSpeechTimeoutMs≫decisionTimeoutMs`+silence). **Bug found & fixed via this test:** human/machine detection initially never fired — the FreeSWITCH→mediajam migration renamed transcription events to `stt.transcription` (gather/transcribe/listen migrated via `sttEvents()`), but `amd-utils.js` still registered the legacy `deepgram_transcribe::transcription` listener that mediajam never emits, so AMD saw no transcripts (only its `setTimeout` timers fired). Fixed in feature-server `lib/utils/amd-utils.js` (route AMD's listener registration through `sttEvents()`). `amd_stopped` is not asserted on the machine path (deferred: AMD keeps avmd running for a beep post-machine). **Skip-stubs:** `amd_tone_detected` — mediajam has a Go mod_avmd port (`internal/audiofx/avmd.go`), but a clean 1000Hz sine over G.711 µ-law didn't trip it (needs a codec-robust beep fixture); `amd_error` — separate feature-server bug: `amd-utils.js` emits it on event name `amd_error` while `dial.js` only listens on `amd`, so it never reaches the actionHook. |

---

## Tier 5 — AI verbs (credential-gated)

Each row requires provider credentials; tests skip with a clear reason if absent.

| # | Verb | Creds required | Feature | Contract | Schema source | Notes |
|---|---|---|---|---|---|---|
| 5.0 | `agent` | DEEPSEEK_API_KEY (inline auth) + Deepgram (in-jambonz cred + offline STT) | ☑ | ☑ | local + upstream | 14 tests cover round-trip echo, eventHook (`user_transcript`/`llm_response`/`turn_end`), `greeting:true`, `actionHook` on end (call_sid + completion_reason + customerData), `toolHook` round-trip (function call → JSON body reply → LLM speak), a second `toolHook` test proving argument extraction (`TestVerb_Agent_ToolHook_Arguments`: `get_weather(location)` populated from real user speech, e.g. "What is the weather in Chicago?" → `arguments.location=="Chicago"`, corroborated by `turn_end.tool_calls`) — so tool tests now cover both parameterless AND argument-populated function calls, `bargeIn` + `user_interruption`, `noResponseTimeout` re-prompt, `turnDetection:"krisp"`, `noiseIsolation` 3 variants (krisp/rnnoise/object), and ElevenLabs `eleven_v3_conversational` / `eleven_v4_turbo` TTS (`TestVerb_Agent_ElevenlabsV3Conversational`, `TestVerb_Agent_ElevenlabsV4Turbo`: barge-in redial, then a turn after 25s idle past the Text to Dialogue timeout). KugelAudio TTS: barge-in reply heard after the cancel (`TestVerb_Agent_Kugelaudio_BargeIn`), and the interrupted turn trimmed to what the caller heard via word timestamps (`TestVerb_Agent_Kugelaudio_HistoryTrimmedToSpoken`). AssemblyAI TTS: barge-in reply heard after the Cancel (`TestVerb_Agent_Assemblyai_BargeIn`), and the interrupted turn trimmed via word boundaries (`TestVerb_Agent_Assemblyai_HistoryTrimmedToSpoken`). KugelAudio Clarity noise isolation: `TestVerb_Agent_NoiseIsolation_Kugelaudio` (shorthand, default lookup of the account's unlabelled `use_for_noise_isolation` credential) echoes a prompt spoken over white noise, and a background `config.listen` fork proves the noise-only lead was filtered. Svara TTS: barge-in reply heard after the socket is dropped and redialed (`TestVerb_Agent_Svara_BargeIn`); not an alignment vendor, so no history-trim test. jambonz turn detection and interrupt prediction (`jambonz_tt_test.go`, `jambonz_ip_test.go`): `turnDetection:"jambonz"` must end the turn and produce a reply; with `bargeIn.strategy:"interruptPrediction", vendor:"jambonz"`, speech over the greeting must raise `user_interruption`. Detail: the interrupt-only session under STT turn detection, and the end-to-end benches `TestBench_TurnDetection` / `TestBench_TurnDetectionMulti` (opt-in, need `TT_BENCH_DIR`; configs `<vendor>+ip` add interruptPrediction). `llm.fallback` (`agent_llm_fallback_test.go`): the agent still echoes the prompt and the actionHook reports one `llm_fallback` entry when the primary has a bad key (openai→deepseek), never answers within `fallbackTimeoutMs:1` (deepseek→openai, needs `OPENAI_API_KEY`), or has no credential for its label (anthropic→deepseek, skipped at start). Against a scriptable fake OpenAI server on the webhook tunnel (`internal/webhook/fakellm.go`, `/llm/<test-id>/v1`): a 402 on the turn after a tool call hands the conversation to deepseek, which answers from the carried-over tool result without calling the tool again; a persistent 429 with `Retry-After: 20` gets one quick retry, then falls back within seconds (no SDK backoff); a stream cut after text was spoken does not fall back and ends with `llm_failure`. Per-test routing for hooks without customerData via `?X-Test-Id=` query param. Drift: latency.{stt_ms,eot_ms,llm_ms,tts_ms,tool_ms} + turn_end.{confidence,tool_calls} added to `schemas/callbacks/agent-turn.schema.json` with TODO upstream. |
| 5.1 | `llm` | vendor API key (Deepgram Voice Agent used for toolHook coverage) | ☑ | ◐ | local | `TestVerb_LLM_Deepgram_ToolHook` (`tests/verbs/llm_test.go`) — first tool-calling coverage for the `llm` verb: declares `get_weather` under `Settings.agent.think.functions`, wires a verb-level `toolHook`, asserts the Voice Agent emits a function call (`args.location=="Chicago"`) and that a dynamic `FunctionCallResponse` envelope (returned via new `Session.ScriptActionHookBodyFunc`, needed to echo the live `tool_call_id`) round-trips to a spoken reply. Contract: local `schemas/callbacks/llm-tool.schema.json` (requires `args`), log-only validation, `TODO: upstream`. **Drift**: the `agent` verb's toolHook payload uses field `arguments` (row 5.0) while the `llm` verb's toolHook payload uses field `args` — candidate upstream doc/schema clarification. `eventHook`/`actionHook` for `llm` remain untested. ElevenLabs (`elevenlabs_llm_s2s_test.go`, needs `ELEVENLABS_API_KEY`): `TestVerb_LLM_ElevenLabs_DTMF` provisions its own agent, sends caller DTMF with `llmOptions.dtmf` and asserts each entry (`1234#` finish-on-key, `567` inter-digit timeout) is ONE user turn the agent reads back, that `llm:update` `user_message` reaches the agent, and that ElevenLabs' stored transcript has exactly the dtmf turns. Contract: local `schemas/callbacks/llm-elevenlabs-event.schema.json`, `TODO: upstream`. |
| 5.1a | `llm` vendor `gptlive` (OpenAI GPT-Live GA) | GPTLIVE_API_KEY + Deepgram (prompt TTS + offline STT) | ◐ | ☑ | local | 4 tests (`gptlive_llm_s2s_test.go`): session start + audio both ways (`Session`), Responses-delegation tool call → `response.item.create` → `response.create` → result spoken (`ToolHook`), agent opens via `session.commentary.append` (`AgentSpeaksFirst`), and barge-in (`BargeIn`: mediajam reports `output_audio.playback_stopped{interrupted}`, recording goes quiet within 4s, story's last sentence never heard, interrupting question answered). Feature ◐: hangup/handoff, mcpServers, a forced client delegation, mid-call `session.update`/mute and graceful `session.close` still untested. Contract ☑: every test's `assert-contract` step validates eventHook payloads against `callbacks/llm-gptlive-event` (per-type rules) and the toolHook against `callbacks/llm-tool`; a violation fails the test. |
| 5.2 | `lex` | AWS access key + secret | ☐ | ☐ | local | Lex V2 session; intents + transcription. |
| 5.3 | `dialogflow` (CX) | Google service-account JSON + `DIALOGFLOW_AGENT` | ☑ | ☐ | local | `TestVerb_Dialogflow_CX` (`tests/verbs/dialogflow_test.go`) — three-turn client-side tool-call round trip against a CX Playbook agent: `tool_calls` event → `toolHook` → `{outputParameters}` → `dialogflow_cx_tool_result` primes the next turn. Turn-1 (`getGeolocation`) assertions strict; turn-2 (`getFlights`) soft, since the playbook LLM occasionally skips the tool. Welcome event / intent event / actionHook-on-end still untested. |
| 5.3a | `dialogflow` (CES) | Google service-account JSON + `DIALOGFLOW_CES_APP` | ☐ | ☐ | local | `TestVerb_Dialogflow_CES` (`tests/verbs/dialogflow_ces_test.go`) — regression test for the CES tool-call stall (mediajam emitted no `tool_calls` event for CES and had no tool-result send path, so a client-side tool was never answered and the turn hung). Proves the mid-stream path: `tool_calls` → `toolHook` → `dialogflow_ces_tool_result` → `dialogflow.toolResult` → `SessionInput.tool_responses` on the open `BidiRunSession`. Strict assertions: a toolHook callback with a correlatable `tool_call.id`, populated `tool_call.args`, an eventHook `tool-calls` delivery, and — the load-bearing one — the agent must speak OUR canned tool output back (expected tokens derived from it, >=2 required), which is what distinguishes "received the result" from "hallucinated a plausible reply". Verified by mutation. Prompts + canned output are hardcoded fixtures (as in the CX test); only the app coordinates are env-supplied. **Blocked on a provisioned CES app** — a CES app is a different GCP resource from a CX agent, so `DIALOGFLOW_AGENT` cannot stand in; skips until `DIALOGFLOW_CES_APP` is set. Also requires mediajam + `@jambonz/mrf` + feature-server deployed together. |
| 5.3b | `dialogflow` (ES) | Google service-account JSON | ☐ | ☐ | local | Untested. |
| 5.4 | `rasa` | Rasa server URL | ☐ | ☐ | local | REST channel; prompt played; user/bot messages. |
| 5.5 | built-in `hangup` (agent + llm) | OPENAI_API_KEY (inline auth) + Deepgram (in-jambonz cred + caller-utterance TTS) | ☑ | ☑ | upstream | 2 tests (`builtin_hangup_test.go`). Sibling of built-in `handoff`. Verb carries a `hangup:{reason}` block → runtime injects a `hangup` tool. Agent (cascaded, forced first-turn call) + llm (OpenAI s2s, conversational "I'm done" trigger). Asserts the observable contract: server-initiated BYE (`EndReason=="remote-bye"`, test never calls Hangup), `X-Reason` header on the BYE carries the reason, and the verb actionHook reports `completion_reason=="hangup"`. |

---

## Tier 6 — Call-control PUT matrix

All variants of `PUT /Accounts/{sid}/Calls/{CallSid}`. Body shape contract-validated per variant.

| # | Action | Body key | Feature | Contract | Schema source | Notes |
|---|---|---|---|---|---|---|
| 6.1 | Redirect mid-call | `call_hook` | ☐ | ☐ | fern (calls.yaml) | |
| 6.2 | Whisper | `whisper` (verb array) | ☐ | ☐ | fern + verb schemas | |
| 6.3 | Mute / unmute | `mute_status` | ◐ | ☐ | fern | `TestMute_{ParentLeg,ChildLeg}_Directional`: `mute_status` on the parent (sbc-inbound) or dial child (sbc-outbound) leg must silence that leg (its audio and DTMF stop reaching the other party) while it still hears the other party, and `unmute` must restore it (windowed RMS, polled since the 202 returns before the INFO lands). Feature ◐: conference mute untested. Contract ☐: the 202 body is not schema-validated. |
| 6.4 | Listen status (pause/silence/resume) | `listen_status` | ☐ | ☐ | fern | |
| 6.5 | Conference mute/hold | `conf_mute_status`, `conf_hold_status` | ☐ | ☐ | fern | |
| 6.6 | Conference participant ops (tag/coach/mute/hold) | `conferenceParticipantAction` | ☐ | ☐ | fern | |
| 6.7 | Record start/stop/pause/resume | `record` | ☐ | ☐ | fern | SIPREC vs cloud variants. |
| 6.8 | DTMF inject | `dtmf` | ☐ | ☐ | fern | |
| 6.9 | SIP in-dialog request | `sip_request` | ☐ | ☐ | fern | INFO / MESSAGE / NOTIFY. |
| 6.10 | Transcribe status | `transcribe_status` | ☐ | ☐ | fern | |
| 6.11 | Call status override | `call_status` (completed / no-answer) | ☐ | ☐ | fern | |
| 6.12 | Child call hook | `child_call_hook` | ☐ | ☐ | fern | |

---

## Tier 7 — WebSocket API

Scope: alternative to webhooks + `PUT /Calls/{sid}`. Separate test package `tests/ws/`. Same schema-validation mechanism, `async/call.yml` as source.

| # | Channel | Direction | Feature | Contract | Schema source | Notes |
|---|---|---|---|---|---|---|
| 7.1 | `callControl` session open | jambonz→us | ☐ | ☐ | fern (async) | `sessionNew`. |
| 7.2 | Verb array response | us→jambonz | ☐ | ☐ | fern (async) | `verbPayload`. |
| 7.3 | Redirect / dial / record / whisper commands | us→jambonz | ☐ | ☐ | fern (async) | Covers Tier 6 surface over WS. |
| 7.4 | Conference / listen / DTMF / TTS-stream commands | us→jambonz | ☐ | ☐ | fern (async) | |
| 7.5 | `llm` channel | bidirectional | ☐ | ☐ | fern (async) | Tool calls; events. |
| 7.6 | `tts` channel | bidirectional | ☐ | ☐ | fern (async) | Streaming TTS tokens. |

---

## Schema-source health

As of this document's creation, the gap list to fill with hand-rolled local schemas (or upstream PRs to `jambonz-fern-config`):

- Most verb action-hook payloads (`gather`, `dial`, `amd`, `recording`, `listen`, `play`, `dialogflow`, `lex`, `rasa`, `message`, `sip:refer`, `sip:request`, `redirect.statusHook`).
- 25+ verb request schemas (everything beyond `say` and `play`).
- `recording_hook`, `queue_event_hook`, `messaging_hook`, `sipRequestWithinDialogHook` body shapes.

Each gap becomes a `smoke-tester/schemas/<hook-or-verb>.json` with a top-line comment linking to the MDX page it was derived from and a `TODO: upstream to jambonz-fern-config` marker. When upstream merges the schema into `jambonz-fern-config`, the local file is deleted and the loader switches to the YAML path — this directory shrinking over time is an explicit signal of convergence.

## Related documents

- [ADR-0015](adr/0015-contract-testing.md) — contract-testing decisions.
- [ADR-0007](adr/0007-three-sip-test-modes.md) — SIP modes applied across Tiers 3–6.
- [ARCHITECTURE.md](../ARCHITECTURE.md) — system architecture.
