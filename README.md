# HHC CLI

The command-line interface for Hallelujah Home Church software (家教會軟體 CLI).
Current command groups cover account access, recording workflows, installation
and updates. Existing recording commands and JSON contracts remain compatible.
See [command architecture](docs/command-architecture.md) to add another domain.

Local HLS validation runs up to three rendition probes concurrently after
encoding. Fragments within each rendition remain sequential for continuity
checks. Any failure cancels and joins the other probes before cleanup; all
renditions must pass before package finalization. Interactive progress shows
480p/720p/1080p together, while JSON keeps its per-rendition event schema.
Concurrency increases peak CPU/disk demand; it does not imply a threefold speedup.

Preparation preserves the planned container duration when track tails differ:
short audio is padded with silence and short video holds its final frame until
the shared output limit. Rendition, playlist and packet validation tolerances
remain unchanged; longer audio is not discarded to match a shorter video track.

`recordings upload FILE --prepare --title TITLE --cover PATH` optionally selects
a custom cover; prepared HLS directory uploads accept the same flag. The image
must be a regular JPEG/PNG file, at most 5 MiB, 24 MP and 8192 pixels per edge,
with exact 16:9 dimensions. Normalize non-default EXIF orientation first; the CLI
does not crop or rotate. Preflight and an operation-owned SHA-256 snapshot happen
before encoding or remote mutations. Original video and image files are retained.
The cover stays outside the HLS inventory and digest.

Add `--permanent` to an upload of a source file with `--prepare` or a prepared
HLS directory to retain the recording indefinitely. Without this flag the
server applies its configured retention period. The CLI uses the existing
recording write permission and confirms permanent retention before creating
the upload package. A ready package must confirm the policy again. With
`--publish`, the CLI also checks the recording version and publication receipt.

Permanent uploads use journal schema 3, including uploads with a cover.
Other cover operations use schema 2 and ordinary uploads retain schema 1.
Older CLIs refuse journal schemas they cannot resume. `resume` uses the same operation
ID/profile, checks accepted remote uploads and selection receipts before local
input, and waits up to ten minutes for a cover per invocation. Cover failure
leaves ready HLS intact and prevents requested publication. Selection uses a
durable key and If-Match, then publication binds the resulting version. Manual
cover changes or publication changes stop with conflict rather than restoring
historical state. Generated HLS is cleaned when ready, even if the cover fails;
the owned cover snapshot is cleaned after selection or the 24-hour inactivity
sweep. A swept snapshot can be recreated only from an identical original hash.
`version` and the signed release manifest retain `journalSchema=1` as the baseline
protocol for existing managed updaters; `supportedJournalSchemas=[1,2,3]` advertises
the new CLI's capabilities. The release manifest shape is unchanged, so previously
released strict updaters can verify and install the new bundle.

JSON schema v1 results add `coverState` (`not_requested`, `pending`, `processing`,
`selected`, `failed`, `conflict`) and optional `coverId`. Requested covers require
`coverState=selected`, `requestedActionSatisfied=true` and exit 0; media readiness
and `publicationState=published` remain separate evidence. Add `--publish` only
when publication is explicitly authorized. Backend and Gateway compatibility
must be verified before releasing the CLI through the existing merged-tag workflow.

Production activation and device acceptance are tracked separately from builds.
The implementation contains the versioned
HLS inventory/digest contract, independent source/package budgets and source
rendition planning, bounded ffprobe metadata parsing and the fixed CPU encode
arguments, measured-bandwidth master playlist builder and bounded streaming
package inventory assembly, with actual 65-second dual-rendition tests at 2 and
30 fps. Bounded init+fragment probes now measure codecs and verify packet/A/V
continuity, playlist closure and rendition start alignment. Sparse video limits
x264 lookahead and disables B-frames below 20 fps to preserve fragment alignment;
normal 24–30 fps retains medium's 40-frame lookahead and three B-frames.
Local probe/encode processes use bounded output and native process-tree
cancellation (Windows Job Objects and macOS process groups), not shell/PATH
execution. The actual fixture probes its source through this runner before
planning and uses it for both encoded renditions.
Source handles deny concurrent writes/deletion on Windows; macOS uses a native
copy-on-write snapshot and refuses unsupported filesystems rather than copying
the entire source. Native source checks run on both supported OS families;
they are not FFmpeg bundle or GPU acceptance.
The service-token transport uses Account HTTPS/client-secret-basic, bounded
responses and exact recording scopes, refuses redirects/refresh/cookies, and
redacts bearer output. The human transport uses PKCE S256, a bounded one-shot
loopback callback and a system-browser launcher; `NoInput` never starts it.
Human renewal makes one noninteractive refresh request, requires the current
issued scope, rejects scope escalation and returns the rotated credential even
when only `offline_access` remains. Profiles hold an OS lock and save a rotation
fence before exchange, then save the new credential before returning its token.
A crash or lost response requires login instead of replaying a consumed token.
Human revocation uses the existing Account native revoke endpoint once, with
no redirect, browser or credential echo. Profile logout clears local credentials
even when remote revocation cannot be confirmed and reports that failure.
Credentials are one atomic native item per lowercase profile, held in Windows
Credential Manager or macOS Keychain, with no plaintext fallback or GUI prompt.
macOS requires a cgo-enabled native build linked to Apple's frameworks. Native
store tests use disposable fixture entries; real agent logon contexts and
credential access across signed application updates still need acceptance.
The development executable now supports `version` and `auth login/status/logout`,
including noninteractive service login through `--secret-stdin`, hidden terminal
input, safe JSON results and exit codes. Profiles bind renewal to the issuer's
principal, client and credential IDs. JSON human login never opens a browser.
Recording upload requires the deployed HLS and service-principal API contracts.
`recordings get ID` queries the authenticated CMS recording projection, with
one bounded same-principal renewal on 401 and no redirect or response-body echo.
It reports metadata only; a successful query does not establish HLS readiness.
The recording transport verifies each local object's hash and size before one
bounded, credential-isolated presigned PUT. It rejects redirects and unsafe
targets; PUT acceptance is never reported as package readiness. Signed targets
are redacted from formatting and JSON output.
Operation journals now pin intent and observed remote identifiers under native
locks, use platform-specific flushed replacement, and refuse unknown schemas.
Resume must still query the server: local journals are not proof of readiness.
Prepared HLS directories can now use `recordings upload DIRECTORY --title TITLE
--profile NAME --operation-id UUID [--publish]` and `recordings resume UUID
--profile NAME`. Both accept `--json --no-input --timeout 4h`. The journal pins
identity, content digest and publication precondition; server paging determines
missing objects, with at most three isolated PUTs and 100 signed objects per batch.
The command waits for remote ready, preserves user-owned packages and never
interprets 202 as completion. Interrupted operations keep their original key.
`recordings publish ID --profile NAME --operation-id UUID` uses the same durable
publication path. Transient control calls have three attempts with bounded backoff
and Retry-After; ambiguous completion first queries server status. A rejected
upload URL is re-signed only once. Permission and state conflicts never retry.
The CPU preparation pipeline now holds a native stable source, preflights disk
space, monitors generated-byte/free-space budgets, measures actual fragments and
atomically finalizes a new package without overwriting existing output. Local
tests verify source preservation and snapshot/scratch cleanup. Native CI now also
runs actual CPU media fixtures on Windows and macOS.
`recordings upload FILE --prepare` connects automatic hardware/CPU preparation to the
same upload operation, verifies the embedded tool manifest before execution,
and pins the stable source fingerprint before encoding. Its private generated
tree is removed only after remote ready, including when publication then fails.
Ready resume queries the server before touching source, local media or FFmpeg;
it retains a small result receipt and does not re-encode or re-upload. A failed
cleanup returns nonzero; `cleanupBytesRemaining` is null when unknown and zero
only after successful managed cleanup. Original sources and user packages remain.
Standalone `recordings prepare FILE --output DIRECTORY --operation-id UUID`
requires no login and keeps the explicit output. Its tracked scratch directory
lives on the output volume; finalization never replaces an existing directory.
`recordings resume UUID` also resumes local preparation without a profile,
rehashing a saved output rather than encoding again after a finalization crash.
Recording commands also sweep owned, unlocked temporary workspaces after 24 hours
of inactivity or the saved upload-session expiry. Journals/receipts, active work,
originals and explicit outputs are retained. Cleanup failures are reported on
stderr. `HHC_CLI_OPERATIONS_DIR` may point to an absolute directory on a larger
disk; it changes only operation storage, never native credentials/profile locks.
Tests set it to a private temporary directory so maintenance cannot sweep real
user operations. Keep it unchanged when resuming an operation.
The native command fixture builds a real CLI with embedded fixture-tool hashes,
then exercises prepare and resume without changing its Chinese-path source.
Native CI also builds bundled FFmpeg and round-trips application archives on
both supported platforms. Public releases are produced only by the merged-tag
workflow below; CI artifacts alone are not production acceptance.
Inventory assembly rejects missing/extra files, symlinks and size violations;
it does not establish server-side encoded-media readiness.

## Managed installation and explicit updates

The implementation now supports `hhc install --directory ABSOLUTE_NEW_DIRECTORY`
and `hhc update [--check]`, with `--json --no-input` for automation. Neither needs
an account login. Release builds embed the public trust key; unconfigured
development builds fail closed with
`release_trust_unavailable` instead of downloading unsigned code.

From a verified release, choose a new user-writable directory whose parent exists
(for example `%LOCALAPPDATA%\HHC-CLI` on Windows or
`~/Library/Application Support/HHC-CLI` on macOS, expanded to an absolute path).
Install downloads the signed current stable bundle, verifies it, and creates:

```text
HHC-CLI/
  hhc[.exe]             stable launcher; invoke this entrypoint
  current.json         atomic current/previous version selection
  versions/<version>/  CLI, bundled tools, skill, licenses and sources
  skills/hhc/SKILL.md   stable skill router; use in place
```

Installation never overwrites an existing directory, changes PATH, elevates
privileges, or moves account credentials or operation journals. Configure PATH
explicitly if desired; a portable binary's `update` reports
`managed_install_required`. Agent-owned copies of the versioned skill are not
silently replaced. Keep the stable router in place, or explicitly copy a matching
versioned skill into your agent's skill directory.

Update verifies an Ed25519-signed manifest and SHA-256 before extracting or
executing the new version, checks its tool bundle offline, and switches the
version pointer only after success. Active managed commands make updates return
`operation_busy`. Old bundles remain for safe recovery; this consumes one bundle
per installed version. No background update, forced termination or source cleanup
is performed. Release-manifest signatures are not Windows Authenticode or Apple
Developer ID/notarization; those platform-signing guarantees are not claimed.

The approved target is Windows amd64 and macOS arm64, bundled FFmpeg, local HLS
preparation, human/service login, resumable direct upload, explicit publication
and signed manual updates. Original recordings are never deleted by the CLI.

Preparation shares one source decode across simultaneous HLS outputs: 480p
(800 kbps video), 720p (1.5 Mbps), and 1080p (3 Mbps), each with 128 kbps AAC
and 30-second segments. Lower-resolution sources are never upscaled; duplicate
sizes are omitted. Existing two-quality packages remain resumable. Progress
reports the combined output names, such as `720p+1080p+480p`, in one bar.
The package limit remains 10 GB. Multi-output encoding avoids repeated source
decoding but does not promise a GPU speedup; real-device throughput varies.

Windows preparation uses NVIDIA NVENC directly, without hardware-selection
probes or any QSV/AMF/CPU fallback. Unsupported devices, drivers or settings stop
the operation at `encode_nvenc`; retain its operation ID and resume after fixing
the cause. The bundled NVIDIA headers require Windows driver 610.0 or newer;
the GPU itself must also support NVENC. Encoding success on real Windows GPUs
remains a separate device acceptance gate, not a claim from hosted CI.
NVENC uses the `h264_nvenc-hq-v2` preset without B-frame reordering so presentation
timestamps do not add reorder offsets to HLS fragment boundaries. Bitrates, P6/HQ,
adaptive quantization, and the server's 100 ms audio/video checks remain unchanged.
Disabling B-frames trades some compression efficiency for simpler fragment timing.
Existing `h264_nvenc-hq-v1` operation journals remain resumable; failed preparation
uses the new preset when resumed with the same operation ID. CPU-only CI tests the
long fractional-rate mux path, not real NVIDIA output or the user's source.
macOS probes VideoToolbox and falls back to libx264 medium. A macOS hardware encode may
restart on CPU once only after an independent synthetic probe also fails;
source corruption, cancellation, disk pressure, and cleanup failures do not
trigger this restart. The operation deadline never resets. All renditions are
regenerated together, never mixed across encoders. VideoToolbox disables B-frame
reordering to meet the same strict fMP4 timing validation as the server.

`hhc`, `hhc -h` and `hhc --help` show a short Chinese command overview. Use
`hhc recordings -h` or `hhc auth -h` for each command group, and
`hhc recordings upload -h` for examples and all supported upload options.
Help does not start login, media processing or an upload operation.

Progress goes to stderr (numeric JSON events with `--json`); stdout remains one
final result. Progress may be dropped when its consumer is slow and is never
evidence of upload, validation or publication. Completed encoding metadata is
retained in the operation journal. macOS hardware preparation has been tested
with the native CI-built FFmpeg bundle; Windows GPU presence/driver behavior and
real congregation-recording quality still require device acceptance.

Interactive stdin/stderr terminals show encoding and upload as a single updating
progress bar, adapting to the terminal width without ANSI cursor commands.
New frames fit the current width; terminals that reflow existing text when resized
may leave an earlier frame on a preceding row.
Encoding retains rendition, encoder and speed when space permits. Upload progress
counts bytes of server-confirmed objects plus successful PUTs; rejected/retried
PUTs are not double-counted. A transferred 100% is not ready: server processing
shows a separate waiting-for-validation status. Progress ends on its own line
before the unchanged final result or full error diagnostic. `--json`, `--no-input`,
redirected/nonterminal stderr and `TERM=dumb` retain existing line-based output;
the upload byte observer does not change journal fields. Validation emits the
processing events described below.

Processing progress now reports the server phase, attempt, elapsed time and
verified object count when available. Five minutes without actual progress is
shown independently of the heartbeat; it is advisory, not a failed job. Old
servers remain supported with unknown progress. `--json` adds safe
`processing_progress` events to stderr; stdout and journals remain unchanged.
After encoding, local HLS checking shows rendition/segment counters and elapsed
time before upload. Encoding or counter completion never establishes ready.

## Maintainer release workflow

`Release` accepts stable `vMAJOR.MINOR.PATCH` tags only when their commit is
already included in `origin/main`. It reuses the native media-bundle workflow,
runs actual encoding tests, builds both native CLIs and launchers, embeds the
tool hashes and public release key, and round-trips each archive through the
updater's bounded extractor. Bundles include FFmpeg/x264 corresponding source,
build configuration and license notices, Go/dependency notices, and matching
agent skill files. PR artifacts use version `0.0.0` and are not public releases.

Maintainers must provision the repository variable `HHC_RELEASE_PUBLIC_KEY`
(64 lowercase hexadecimal characters) and Actions secret
`HHC_RELEASE_SIGNING_KEY` (base64-encoded Ed25519 32-byte seed) before tagging.
Only the publish job receives the private key. The signer verifies the pair,
signs exact `release.json` bytes and creates `SHA256SUMS`; GitHub publication
never replaces existing assets. Missing keys stop release, without unsigned
fallback. Provisioning credentials is not itself evidence of a published release.

The first downloaded CLI must come from the trusted repository release; the
embedded-key update mechanism does not independently establish initial trust.
Windows SmartScreen and macOS Gatekeeper prompts may remain because these are
not Authenticode-signed or Apple-notarized application distributions.

### Diagnosing local failures

Preparation failures report a fixed pipeline stage. `media_process_failed`
includes the process stage, exit code and numeric OS error (`os=0` means no OS
code was captured). Paths, source metadata and raw tool stderr are not emitted.
Preserve the operation ID and journal; do not create another upload to diagnose
a failure. After the cause is resolved, resume the same operation under the
same OS user, profile and operation storage directory. This diagnostic output
does not establish that a particular source, GPU or Windows environment works.

Encoded-output checks report `hls_validate`, separate from an encoder process
failure. Diagnostics identify the rendition, zero-based segment (`-1` means a
rendition/playlist check), fixed check name, and relevant numeric/boolean facts.
For example, `packet_fields packet=0 ... duration_missing=true` identifies a
missing packet duration without emitting raw probe output. JSON uses the same
safe message and existing error/exit/recovery codes. Validation thresholds,
encoder selection and journal schemas are unchanged. A progress value of 100%
only describes encoding; it does not establish HLS validation or remote ready.

MKV inputs omit the MOV-only `enable_drefs` option: ffprobe accepts that option
on Matroska while ffmpeg rejects it before decoding. Native auto-preparation
tests include MKV/FLAC, alongside the existing MP4/AAC tests. MOV/MP4 still
explicitly disable external data references; the local-file/protocol and
container allowlists remain enforced for every supported input.

Download cleanup retries Windows sharing/lock violations for at most 1.5 seconds.
Persistent failure reports `update_cleanup_failed` with a nonzero exit even if
`data.installed=true`: the installation committed, but cleanup did not finish.
Do not rerun `install` over that directory or delete the installation/journals.
Confirm the selected version with the stable launcher's `version --json` and
retain the cleanup failure for investigation. No permissions are changed and
no locking process is terminated. Both install and update use this policy.

## Verification

Development commands (the new Account producer contract must be released before
real authentication can work):

```sh
go run ./cmd/hhc version --json
go run ./cmd/hhc auth login --profile personal
go run ./cmd/hhc auth login --service-principal --client-id CLIENT_ID --profile uploader
go run ./cmd/hhc auth status --profile uploader --json
go run ./cmd/hhc auth logout --profile uploader --json
```

For explicit provisioning, supply one credential line through a private stdin
pipe and add `--secret-stdin --no-input --json`; never place secrets in arguments,
shell history or agent prompts. Use `--scope` with space-separated recording
scopes for a principal with fewer than read/write/publish grants. Service logout
clears only this local profile, not the organization's credential.

```sh
go test -race ./... -count=1
go vet ./...
```

Actual media tests use explicitly supplied absolute test-tool paths:

```sh
HHC_TEST_FFMPEG=/absolute/path/to/ffmpeg HHC_TEST_FFPROBE=/absolute/path/to/ffprobe HHC_REQUIRE_MEDIA_TESTS=1 go test -race ./... -count=1
```

Those tools are fixtures, not the production bundle. CI requires actual media
tests; cross-compilation does not run them on the target OS.

The Asset producer golden digest is pinned in tests. Cross-compilation checks
are not native Windows/macOS media, credential or update acceptance.

Recording API failures report the request stage and HTTP status. Missing resources
(404), conflicts (409), changed versions (412), and missing preconditions (428)
have separate messages. When CMS returns `recording_draft_limit`, creation reports
the two unfinished ordinary-upload limit; broadcast drafts do not consume it.
Resolve the cause and use `hhc recordings resume OPERATION_ID` with the original
operation instead of starting another upload. Older servers returning a generic
409 remain an unspecified conflict; the CLI does not guess a quota failure.

JSON error results retain schema 1, existing `code`, exit status, retryability and
`resumeOperationId`, with optional `stage`, `httpStatus` and `serverCode` diagnostics.
Only recognized server codes are retained; response messages, tokens and signed
URLs are never printed or persisted.

### 一般繁中週報

用同工本人帳號的獨立設定檔，既有錄影設定檔可保留。首次授權需本人完成
PKCE 登入。服務帳號不支援週報。請先核對完整 PDF、期號、日期和 SHA-256。

```sh
hhc auth login --profile bulletins --scope 'cms:bulletins:read cms:bulletins:write cms:bulletins:publish'
hhc bulletins upload --dry-run --number "$N" --date "$DATE" --file "$PDF" --sha256 "$SHA" --title "$TITLE" --subtitle "$SUBTITLE"
hhc bulletins upload --profile bulletins --number "$N" --date "$DATE" --file "$PDF" --sha256 "$SHA" --title "$TITLE" --subtitle "$SUBTITLE" --json --no-input
hhc bulletins get --profile bulletins --issue-id "$ISSUE_ID"
hhc bulletins publish --profile bulletins --number "$N" --date "$DATE" --sha256 "$SHA" --issue-id "$ISSUE_ID" --asset-id "$ASSET_ID" --version 2 --json --no-input
```

預演只驗本地檔案。上傳只接受新期，回傳的 id 和 versions[0].pdfAssetId
供發布時核對。掃描完成後才送出發布，不通知訂戶。第 1739 期之前由 CMS
再比對 historySource。發布會等候 CMS 回讀，若逾時請先以 get 核對。
這些指令不會核准或發布歷史線上文字。

### 歷史週報核文

```sh
hhc bulletins reading --profile bulletins --issue-id "$ISSUE_ID" --locale zh-Hant --json --no-input
hhc bulletins extract-history --profile bulletins --issue-id "$ISSUE_ID" --asset-id "$ASSET_ID" --version "$CURRENT" --number "$N" --date "$DATE" --sha256 "$SHA" --json --no-input
```

reading 只顯示修訂、待合併、確認與工作狀態，省略原文、審核內容與下載連結。
不加旗標的 extract-history 只為尚未建立線上稿的歷史一般繁中刊本申請第一次擷取。
先用 get 讀取發布後的現行版本。CMS 必須支援 historySource，且原檔已發布、
指紋與清冊相符。收到排程回覆後請用 reading 追蹤，不會自動發稿或通知訂戶。

若首次私人歷史辨識因 `recognition_failed` 失敗，修正原因後可預演一次重試。

```sh
hhc bulletins extract-history --retry --dry-run --profile bulletins --issue-id "$ISSUE_ID" --asset-id "$ASSET_ID" --version "$CURRENT" --number "$N" --date "$DATE" --sha256 "$SHA" --json --no-input
```

預演只讀取刊期、已發布繁中 PDF 的掃描狀態與 SHA-256、線上工作及重試資格。
限定一般繁中第 1739 期以前、線上版本 1、無稿、無發布且未啟用自動發布。
CMS 若未回傳原工作可重試的證明，CLI 會停止。移除 `--dry-run` 並保留
`--retry` 後會再次核對，帶上原失敗工作 ID、原件資料及非零線上版本。
CMS 寫入時另核對原操作者。這項操作不發布、不通知，也不會改走一般擷取。
若發生逾時或狀態已變動，請用 `reading` 查詢，不要重送。

歷史一般繁中初稿排版失敗時，先確認排版問題已修正，再用同工帳號預演。

```sh
hhc bulletins retry-layout --profile bulletins --issue-id "$ISSUE_ID" --asset-id "$ASSET_ID" --version "$CURRENT" --number "$N" --date "$DATE" --sha256 "$SHA" --dry-run --json --no-input
```

這項預演會讀取 CMS，核對已發布 PDF、刊期版本、來源指紋與首次擷取修訂。
只接受尚未編修、未確認、未發布、沒有待合併修訂且排版已失敗的初稿。
移除 `--dry-run` 後，CLI 透過 CMS 的還原功能將同一份初稿存成新修訂，
排程重新驗證版面。還原需要週報發布權限，這一步只建立草稿，不會發稿或通知。
收到錯誤或逾時時先用 `reading` 回查，不要重送。

### 匯入歷史週報結構化稿

僅適用於第 1739 期以前的一般繁中週報。先確認 CMS 與 Gateway 都已支援
`history-imports`。用具有週報讀寫權限的同工帳號操作。準備不超過 4 MiB
的 UTF-8 JSON 一般檔，放在私有目錄，請勿提交至版本庫。檔案依 CMS
`OnlineBulletinHistoryDraftInput` 契約，包含 `dryRun: true`、`canonicalVersion`、
`historySource`（原件資產、期號、日期、SHA-256）、`pages`、`components`
及 `provenance`。若已有空白文件，另須附上原操作者核對過的失敗工作
`historyFailedJobId`。檔案內不可放 `planHash`。

```sh
hhc bulletins import-history --profile bulletins --issue-id "$ISSUE_ID" --file "$DRAFT_JSON" --dry-run --json --no-input
```

預演會將內容送至 CMS 比對已刊登的原件和草稿狀態，不會寫入。核對原始 PDF、
內容及欄位對照後，以預演回條的 `data.planHash` 搭配相同檔案送件。

```sh
hhc bulletins import-history --profile bulletins --issue-id "$ISSUE_ID" --file "$DRAFT_JSON" --plan-hash "$PLAN_HASH" --json --no-input
hhc bulletins reading --profile bulletins --issue-id "$ISSUE_ID" --locale zh-Hant --json --no-input
```

一般匯入只建立私人首稿並排程版面驗證。CLI 僅回傳摘要，沒有核准、發布或訂戶通知。
遇到逾時先回查狀態，相同帳號、來源與計畫的重送可取得原回條。若原件或內容已變動，
請重新核對並預演，不可覆蓋既有草稿。

#### 依原件重建既有私人擷取稿

確認 CMS 已支援 `historyExtractorDraft` 後，沿用上述 `import-history` 指令。
僅限未發布、未核文且未經人工修改的歷史繁中擷取稿。若有簡中線上稿、
版本衝突或其他進行中的工作，請先查明狀態。CMS 會在交易內檢查資格。

使用 `bulletins reading --issue-id "$ISSUE_ID" --locale zh-Hant --profile bulletins --json --no-input`
取得同一份稿件的狀態。重新核對原 PDF 及全部來源範圍，在完整匯入檔中
保留 `pages`、`components` 和新的 `provenance`，另加以下欄位。
範例值須換成實際資料，不可同時提供 `historyFailedJobId`。

```json
{
  "historyExtractorDraft": {
    "documentId": "00000000-0000-4000-8000-000000000051",
    "version": 3,
    "baseRevision": 1,
    "localRevision": 2,
    "extractionJobId": "00000000-0000-4000-8000-000000000061",
    "layoutJobId": "00000000-0000-4000-8000-000000000055"
  }
}
```

`version` 是線上稿版本，用於 `If-Match`，期別版本仍填在最外層
`canonicalVersion`。`baseRevision` 須為 1，`localRevision` 取自
`local.revision` 且須大於 1。兩個工作 ID 分別取自 `extraction.id` 和
`layout.id`。缺少任何資料就停止，請勿猜測或沿用其他期的值。

先用 `--dry-run` 比對回條中的文件 ID、當前版本與修訂。核對後以同一份檔案
及完整的 `--plan-hash` 送件，也可透過 `bulletins session` 分兩行操作。
正式回條須為同一份文件、線上版本及修訂各加一，並含新的排版工作 ID。
`replay=true` 表示取回既有收據。正式匯入遇到 401 或逾時不會自動重送，
請先用 `reading` 查明結果。重建不會核文、發布或通知，亦不適用
`retry-history-layout`。

### 重試歷史匯入首稿的失敗排版

`retry-layout` 仍只處理擷取完成後的首稿。結構化匯入的首稿請另用
`retry-history-layout`。需要原匯入同工帳號與週報讀取、編輯、發布權限。
保留原始匯入用的 JSON 檔，以及正式匯入收據中的 `planHash`、`documentId`
和 `layoutJobId`。若原始檔含有 `historyFailedJobId`，請原樣保留。

```sh
hhc bulletins retry-history-layout --profile bulletins --issue-id "$ISSUE_ID" --file "$DRAFT_JSON" --history-plan-hash "$IMPORT_PLAN" --document-id "$DOC" --layout-job-id "$FAILED_LAYOUT" --dry-run --json --no-input
```

預演只讀取資料。CLI 會比對已刊繁中 PDF、期別版本、檔案指紋和掃描狀態，
確認線上稿仍是版本 2 的第 1 版，未核文、未發布、無自動發布或待合併資料，
且原始排版工作已失敗。確認後只將 `--dry-run` 換成
`--plan-hash "$RETRY_PLAN"`，填入這次重試預演回傳的 `planHash`。

正式送件時，CLI 會再查狀態，並向 CMS 重送原匯入請求以核實收據。
只有 CMS 回傳同一筆匯入的 `replay=true` 且工作和版本全數吻合，
才會還原第 1 版並建立第 2 版，保留失敗紀錄。此操作只重排一次，
不核文、不發布。遇到錯誤先用 `reading` 確認目前狀態，避免重複送件。

### 既有歷史刊期補上簡體 PDF

適用於第 1739 期以前、只有一般繁中 PDF 且已刊登的期別。使用已核對的簡體整期
原檔、期號、日期、簡體標題及 SHA-256。先以 `bulletins get` 取得現行期別版本和
繁中 PDF 資產 ID。兩個命令的預演都會讀取 CMS，不會建立草稿或發布。

```sh
hhc bulletins upload-hans --profile bulletins --issue-id "$ISSUE_ID" --version "$CURRENT" --hant-asset-id "$HANT_ASSET" --number "$N" --date "$DATE" --sha256 "$HANS_SHA" --file "$HANS_PDF" --title "$HANS_TITLE" --subtitle "$HANS_SUBTITLE" --dry-run --json --no-input
hhc bulletins publish-hans --profile bulletins --issue-id "$ISSUE_ID" --version "$AFTER_UPLOAD" --hant-asset-id "$HANT_ASSET" --asset-id "$HANS_ASSET" --number "$N" --date "$DATE" --sha256 "$HANS_SHA" --dry-run --json --no-input
```

上傳預演通過後，移除第一行的 `--dry-run` 上傳。取回應的 `data.issue.version`
與 `data.assetId` 作為第二行的 AFTER_UPLOAD 與 HANS_ASSET。上傳後期別會暫時
標為草稿，繁中版維持已刊。發布預演須等候掃描完成，並核對 CMS 資產狀態的
`checksumSha256`。確認後移除第二行的 `--dry-run`，只發布一般簡中 PDF，不通知
訂戶。成功時兩版都已刊，繁中資產與版次維持不變。

請依期號序列化作業，避免同一期同時進行線上擷取、核稿或發布。CLI 會檢查工作
狀態並以期別版本限制異動。收到錯誤或逾時時，先用 `get` 及 `reading` 回查。
已刊簡中 PDF 不影響後續以繁中原件執行 `extract-history` 或 `retry-layout`。

#### 保留已刊繁簡線上版補上簡中 PDF

若一般歷史週報的繁中 PDF 與兩版線上閱讀都已刊，且簡中 PDF 欄位仍為轉換時
建立的空白草稿，請在上面兩行命令各加 `--preserve-historical-reading`。
上傳的標題與副標須和現有簡中標題與副標完全相同。副標空白時省略 `--subtitle`。
預設流程仍拒絕已刊線上版。保護模式需要 CMS 支援，無法用於換檔、未刊線上稿、
待同步的異動或進行中的轉換。兩個命令皆可在批次登入中使用。

依序執行上傳預演、正式上傳、發布預演與正式發布。每次確認
`data.preserveHistoricalReading` 為 `true`，並核對 `data.reading` 中兩版
文件 ID、版本、修訂、確認狀態、內容及排版指紋與頁數保持相同。已委派核文的
`confirmed` 可為 `false`。本流程不代替個人核文、不重新發布線上版，也不通知訂戶。
預演只能核對可讀資料，正式寫入時 CMS 另會鎖定兩版核文及來源，拒絕不符合的請求。
完成上傳及發布各使期別和簡中 PDF 版號增加一次，均以當下期別版本做條件式寫入。
若傳輸中斷、認證失效或回查不符，請先查核 CMS 狀態。CLI 不自動重送寫入。

### 歷史週報核文與繁簡成對發布

限第 1739 期以前的一般週報。請先確認 CMS 與 Gateway 都支援
`history-releases`，並使用有週報讀取、編輯和發布權限的同工帳號。

先確認本次採用的核文方式。繁中與簡中各自核文，每次只送一個語系。

- **人工核文**。同工本人逐頁核對後，才使用 `confirm-history`。傳入該語系的
  線上版本、期別版本、稿件版次、排版驗證碼與頁數。CLI 會重新比對稿件，
  遇到待核問題就停止，不提供豁免。
- **委託核文**。已獲委託且有外部核文憑證時，使用 `release-history --action review`。
  CMS 會分開記錄委託核文與人工確認。保留核文憑證原件，`--review-digest` 只提交
  憑證的 SHA-256（64 個小寫十六進位字元）。不要把憑證內容貼入命令或批次輸入。
  從該語系 `reading` 的 `local` 取得 `revision`、`contentHash`、
  `layoutValidationHash` 與 `pageCount`，逐一與憑證核對。若排版尚未完成、
  有待核問題或憑證不符，請停止送件。

1. 先用 `reading --locale zh-Hant` 核對繁中線上稿與原 PDF，確認
   `local.reviewCount` 為 0，再依選定方式核文。
2. 重新讀取繁中版本。以 `convert` 預演簡轉，核對結果與原 PDF 的 SHA-256，
   再用該次 `planHash` 送件。等待簡轉與排版完成。
3. 以 `reading --locale zh-Hans` 取得簡中稿。核對簡中稿後以簡中版次、
   驗證碼和頁數另行核文。委託核文時須用簡中稿的內容雜湊和核文憑證。
4. 重新讀取兩稿。核對兩份核文收據後，以 `publish` 預演並成對發布線上稿。
   若須成對撤回，用 `withdraw` 另行預演與送件。

每次 `release-history` 都要用最新繁中線上版本、期別版本、簡中線上版本
以及原始繁中 PDF 的 SHA-256。尚無簡中稿時，繁中委託核文和簡轉可填
`--target-version 0`。簡中委託核文必須提供現有簡中版本。
正式送件僅將 `--dry-run` 換成 `--plan-hash "$PLAN_HASH"`。預演或送件失敗時，
先重新查核狀態，勿直接重送。各個動作不會自動串接。

人工核文時使用下列指令。

```sh
hhc bulletins confirm-history --profile bulletins --issue-id "$ISSUE_ID" --locale "$LOCALE" --version "$ONLINE" --canonical-version "$CURRENT" --revision "$REVISION" --layout-hash "$LAYOUT_HASH" --page-count "$PAGE_COUNT" --json --no-input
```

委託核文時只使用以下預演指令，再按核對結果另行送件。

```sh
hhc bulletins release-history --profile bulletins --issue-id "$ISSUE_ID" --action review --version "$HANT" --canonical-version "$CURRENT" --target-version "$HANS" --sha256 "$SHA" --locale "$LOCALE" --revision "$REVISION" --content-hash "$CONTENT_HASH" --layout-hash "$LAYOUT_HASH" --page-count "$PAGE_COUNT" --review-digest "$REVIEW_DIGEST" --dry-run --json --no-input
```

以下範例適用於簡轉、成對發布或撤回。

```sh
hhc bulletins release-history --profile bulletins --issue-id "$ISSUE_ID" --action "$ACTION" --version "$HANT" --canonical-version "$CURRENT" --target-version "$HANS" --sha256 "$SHA" --dry-run --json --no-input
```

### 週報批次登入

執行 `hhc bulletins session --profile bulletins --json --no-input` 後，每行標準輸入提供一個 JSON 字串陣列，從子命令開始。每行回傳一份 JSON 結果。例如以下指令查詢草稿狀態。

```json
["reading","--issue-id","00000000-0000-4000-8000-000000000041","--locale","zh-Hant"]
```

僅接受 upload-hans、publish-hans、reading、retry-layout、import-history、retry-history-layout、confirm-history 與 release-history。
每次核文、預演和正式送件仍分行執行。依上一行的回覆確認後再傳下一行，
不要把未核對的資料直接導入批次登入。
同一程序使用一個帳號，沿用記憶體中的存取權杖，到期才由既有系統憑證庫續期。
程序結束後仍保留原有帳號設定。第一個錯誤即停止，不能用每行參數改變帳號、
輸出格式或登入方式。每次最多一萬行，啟動八小時後停止接受新指令。
