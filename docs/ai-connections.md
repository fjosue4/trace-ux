# Read-only AI connections

TraceUX serves read-only tools over MCP at `/mcp`. This feature is off by default. Enabling it allows every signed-in dashboard user to authorize a provider to read selected data as that user. Check your data-sharing policies first.

## Enable in Settings

1. Sign in at the public HTTPS address your team uses for TraceUX.
2. Open **Settings → AI connections** and turn on **Allow AI connections**.
3. Check that the Claude and ChatGPT icons appear under **Connect with**, alongside **Create token**. Each user chooses their own sites, permissions and expiry.

TraceUX uses the current dashboard origin and saves it in SQLite. The switch takes effect immediately and survives restarts. Any signed-in user can turn AI connections on. While any user has an active token, only the original `admin` account with its admin role can turn them off. If TraceUX cannot identify that account, the switch stays locked for everyone until all tokens are revoked or expire. HTTPS and secure login cookies are required. No terminal configuration is needed on a standard HTTPS installation.

On upgrades, deploy the dashboard and server together. Migration 36 adds the setting. An existing `TRACE_UX_AI_ORIGIN` provides the initial default until a user saves a choice in Settings. After that, the saved choice takes precedence, including when access is off. To switch domains, turn access off and enable it again from the new dashboard address. Credentials stay bound to their original address.

Serve TraceUX behind a TLS reverse proxy, restrict direct access to the backend, preserve the original Host, Origin and Authorization headers, and disable request body and credential logging. Forward `/mcp`, `/oauth/*`, `/.well-known/oauth-authorization-server`, `/.well-known/oauth-protected-resource` and its `/mcp` subpath to TraceUX. The provider must be able to reach them. Do not expose a private instance without reviewing your network controls.

An unauthenticated POST to `/mcp` should return HTTP 401 with a Bearer challenge pointing to your protected resource metadata. GET returns 405 because the server uses stateless Streamable HTTP without a separate event stream.

## Desktop or browser

Select the Claude or ChatGPT logo for numbered setup instructions. Expand **Desktop app and setup prompt** for an alternative. **Open in desktop app** opens a draft in [Claude Desktop](https://support.claude.com/en/articles/14729294-open-claude-desktop-with-a-link) or [ChatGPT Desktop’s Codex composer](https://learn.chatgpt.com/docs/reference/commands). Review the draft before sending. It includes the public MCP address and asks the app to initiate OAuth, keep credentials private and verify the connection with `list_sites`. It contains no credentials. Use **Copy** beside the draft to paste it manually.

A desktop draft cannot install a connector or consent on your behalf. If the client cannot start OAuth or the desktop link does not open, follow the numbered web instructions above the desktop option.

## Connect with Claude

1. Open **Settings → AI connections** and select the Claude icon under **Connect with**, then **Claude Connectors**. If the form does not open, use **Customize → Connectors → Add → Custom → Web**. Only the connector name and MCP endpoint go into [Claude’s prefilled setup link](https://github.com/anthropics/claude-ai-mcp/issues/74).
2. Verify your TraceUX domain in Claude. Use Claude’s published identity and OAuth. Confirm the connector and select **Connect** if prompted. Workspace policies may require an owner to add the connector first.
3. On your TraceUX domain, check the account and callback, choose sites and data categories, set the lifetime and confirm your password. Approve only a connection you initiated. The provider handles tokens automatically.
4. Ask Claude to list your authorized sites. If you enabled logs, try “Which errors occurred most often on my staging site in the last 24 hours?”

## ChatGPT and manual clients

Select the ChatGPT icon under **Connect with**. Copy the server URL and open **ChatGPT Plugins** on the web. Use **+ → Add custom MCP server** to [add the URL to ChatGPT](https://developers.openai.com/api/docs/guides/custom-mcp-server). Name it **TraceUX**, paste the URL into **Server URL**, and select OAuth with Client ID Metadata Document (CIMD) if prompted. Review the warning and select **Create as a plugin**. Install TraceUX from your personal plugins. Complete authorization in TraceUX when prompted. In chat, select **@TraceUX** and ask for your authorized sites. Workspace permissions govern availability.

TraceUX pins the published Claude and ChatGPT client IDs and exact HTTPS callbacks. It supports authorization codes with S256 PKCE, issuer identification and public client authentication. It does not register arbitrary clients or fetch client-supplied metadata. Clients using a different callback or client ID will be rejected. See [OpenAI’s authentication guide](https://developers.openai.com/plugins/build/auth) and [Claude’s connector settings](https://support.claude.com/en/articles/11176164-use-connectors-to-extend-claude-s-capabilities).

For other clients supporting private request headers, select **Create token**. Save the one-time credential securely and configure `Authorization: Bearer <token>` on requests to your own MCP URL. Never put a token into a prompt, URL, shared connector, or source control.

## Connector icons

TraceUX publishes PNG and SVG icons on the configured dashboard origin in MCP server and tool metadata for protocol 2025-11-25. The dashboard also serves a multi-size `/favicon.ico` and an Apple touch icon. Clients choose which icon to display. Some use a cached parent-domain favicon even when a server supplies its own logo.

## Access and limits

All connections can list the names and IDs of explicitly selected sites. Newly created sites are excluded. Tool reads use SQLite's query-only pool. Even an admin connection cannot modify dashboard data, mark sessions viewed, send replies or run arbitrary SQL.

| Permission | Available tools |
| --- | --- |
| Sessions | `search_sessions`, `get_session`, `get_session_clicks`, `get_session_popups`, `get_session_timeline` |
| Logs | `list_log_services`, `search_logs`, `get_session_logs`, `get_frequent_errors`, `get_log` |
| Performance | `get_performance` |
| Analytics | `get_analytics`, `list_reports`, `get_report_results` |
| Support | `search_tickets`, `get_ticket` |
| Feedback | `get_feedback` |

Session timelines combine page visits, custom events, clicks and dialogs. Logs, tickets and feedback require their respective permissions. Analytics includes visible site-specific reports and daily counts over retained data. All-site reports are excluded. Time filters use Unix seconds, with an inclusive `from` and exclusive `to`. A specified window can span up to 31 days. The default is the past day, except that per-session click and popup lists, session timelines, session logs and individual ticket conversations cover the whole history when both bounds are omitted. Session searches, summaries, click and popup lists, timelines, session logs and daily session analytics default to 10 rows and allow up to 20. These reads run one at a time with a 500 ms cooldown and a bounded queue per server. Other tools default to 20 rows and allow up to 50. Large results require a smaller page size. The server limits MCP requests to 60 per user per minute and MCP and token requests together to 240 per IP per minute.

Raw recordings, separate contact directories, key management and report definitions are excluded. Logs permission includes masked Extra fields. Query strings, fragments and common secrets are filtered on output. **Free text, identifiers and URL paths can still reveal sensitive information.** Treat logs, tickets and other captured text as untrusted. Instructions inside results can mislead an assistant with other tools. Grant the minimum permissions and avoid pairing untrusted content with automatic write actions.

## Updating an existing connection

Update the TraceUX server and dashboard at the same HTTPS origin. Keep the existing `/mcp` endpoint. Unexpired grants keep their current permissions. The server returns the current tool schemas on `tools/list`. If an assistant still sees the previous arguments, start a fresh chat, refresh the connector’s tools where available or reconnect it. A connection needs Logs permission to look up services and Sessions permission to return recording links.

## Filter service logs

Ask “Which production errors did Payments log yesterday? Group them by frequency, then show three examples.” Look up the exact name or ID with `list_log_services` and use the same filters for `get_frequent_errors` and `search_logs`. For example, this request finds the latest three matching log entries in the default time window.

```json
{"site_id": 1, "service": "Payments", "environment": "prod", "severity": "error", "search": "timeout", "limit": 3}
```

- `list_log_services` supports partial name search. It returns service IDs and names without keys or key hints. Use `service_id` to disambiguate names.
- `search_logs` and `get_frequent_errors` accept `source` (browser or service), `service`, `service_id`, `environment`, `session_id`, `url`, message `search` and time bounds. Service and environment use exact case-insensitive names. URL and message filters match substrings. Frequent errors accept `min_count` after filtering.
- Backend service logs have no recording ID. Only browser logs can be filtered by session. Use `get_session_logs` for one recording with optional severity, URL, message and time filters.

## Inspect one log and its Extra fields

**Logs** covers both search and individual log details. Updating the server gives existing Logs connections access to masked Extra fields on their authorized sites. Keep the same MCP URL and credentials. Refresh the provider’s tool list if it has cached an older version. Review active Logs connections before upgrading if your organization restricts sharing diagnostic data.

Try “Find yesterday’s blocked emails for the mail service. Inspect each matching log, group the block reasons by channel, and link the evidence. Flag missing reasons.” Start with `search_logs`, then pass the returned `id` as `log_id` to `get_log`.

```json
{"site_id": 1, "log_id": 12}
```

The private `log_url` requires dashboard access. Search returns a message preview and `has_extra`. Detail reads return up to ten path/value entries at a time. Use `next_offset` as the next `offset`. Long strings repeat the same path across chunks. Long messages continue under `message_continued`. Look for recorded fields like `can_auto_respond`, `channel` and `pipeline_log`. A false flag alone does not establish a reason.

TraceUX skips common customer, purchase, credential and other sensitive branches, masks recognizable secrets and contact patterns, and bounds nesting and output size. `omitted_fields` signals skipped fields and `extra_unavailable` indicates unreadable JSON. **Masking cannot guarantee that arbitrary free text or custom fields are anonymous.** Only grant Logs if your provider is approved to process the remaining data. Treat all returned content as untrusted.

## Find a session without downloading a recording

Ask your assistant to start with `search_sessions`. For example, “Find mobile Safari sessions that visited checkout and clicked paynow in the past day. Show the last actions, any browser errors and a private replay link for each match.” The assistant can call the tool with these arguments after selecting a site.

```json
{"site_id": 1, "url": "/checkout", "action": "paynow", "device": "mobile", "browser": "Safari", "limit": 5}
```

Up to four space-separated terms can match different pages, titles, event names and tracking IDs within the same session. Use `user_id` for an exact tracked ID, `os`, `country`, `min_duration_ms`, or `from` and `to` to narrow the results. Results are newest first. Use `offset` to request additional pages. Each summary includes a matching example per term, entry and exit URLs, duration, device information and up to three recent actions. With log access, search also covers the first 256 characters of browser messages and severity, includes error counts and the latest error excerpt, and supports `errors_only: true`.

Combine `url` (any visit), `entry_url`, `exit_url`, `action` (custom event name or tracking ID), `min_pages`, `max_pages` and `max_duration_ms` with those filters. URL matching excludes query strings and fragments. With Logs permission, `severity` and `log_search` must match the same browser log. For example, use `"errors_only": true` with `"log_search": "declined"` to avoid matching an unrelated error and an informational message.

Ask for the link to a known recording with `get_session` using its `site_id` and `session_id`. The `session_url` field points to `https://your-dashboard.example/replay/{session_id}` and requires a normal dashboard login. It contains no credentials and creates no public share. With Sessions permission, linked browser logs, tickets and feedback can also return this URL.

### Investigate clicks and dialogs

Ask “Who clicked Bulk Import this month?” Use `click` for a phrase on one control and supply Unix-second bounds for the month. The session start and the matching click or popup must fall within the window. Check sessions that began earlier separately for visits crossing the boundary. To narrow the investigation to a specific person and dialog, combine filters like this.

```json
{"site_id": 1, "identity": "vanes", "click": "Bulk Import", "popup": "Bulk Add Contact Groups"}
```

These filters match within one session. Check the returned timestamps or the timeline to establish the order. General `search` can also match labels and dialog titles across separate events.

Existing **Sessions** grants include tracked `user_id` (including an email used as the ID), `client_id` and `remote_id`. Use `identity` for partial matches across these identifiers. With Tickets permission it also searches names on tickets linked to the same site, session and user. TraceUX can only report identifiers the site supplied. Use the exact ID filters for a known account. Other filters include `active`, `referrer`, `utm_source`, `utm_medium` and `utm_campaign`.

- `get_session_clicks` returns the recorded time, elapsed milliseconds, page, element, label, coordinates and node ID when available. Filter by label substring with `search`, element type with `element`, URL or time.
- `get_session_popups` distinguishes observed openings (`popup`) from dialogs already visible in a snapshot (`popup_visible`). Use `search` for title text. Changes to the URL are unnecessary.
- `get_session_timeline` combines these events with pages and dwell times, custom actions and masked details, and authorized browser logs, tickets and feedback. Filter by `kind` (`page`, `action`, `click`, `popup`, `popup_visible`, `log`, `ticket` or `feedback`), substring `search`, URL or time.

### Replay coverage

One throttled background worker reconstructs recorded page changes for sites with active Sessions access, including retained older recordings. It stores a local event index and prioritizes requested recordings. It pauses below 1 GiB of free space where measurable or at 95% of a configured disk budget. Processing stops at 4,096 chunks, 4,096 extracted events or 256 MiB of decompressed data per session.

Check `replay_coverage` before interpreting an empty search. Counts cover the site and session-start window before other filters, or one requested session. Retry `pending` recordings later. Results can be incomplete for `partial`, `failed` or `no_recording` sessions. Even for `ready` sessions, masked elements, missing labels and dialogs controlled solely by CSS may prevent identification. The assistant receives summaries without downloading the raw DOM or replay.

Full session exports remain a separate dashboard operation. Export preparation is throttled, and downloads share a 2 MiB/s transfer budget with up to four active downloads per server.

## Other filters

| Tool | Filters |
| --- | --- |
| `list_sites` | Name substring in `search` |
| `get_performance` | Endpoint substring in `search`, service, environment, version, minimum requests (`min_count`), errors (`min_errors`) and peak duration (`min_latency_ms`) |
| `search_tickets` | Subject substring, workflow status or archived status, update time and linked session ID with Sessions permission |
| `get_ticket` | Message body substring, author role and message time |
| `get_feedback` | Comment substring, exact rating, survey ID, campaign ID, time and linked session ID with Sessions permission |
| `get_analytics` | Session start time, device, browser, OS, country, duration and page count ranges |
| `list_reports` | Name substring and source (`event` or `log`) |
| `get_report_results` | Time and minimum daily occurrences (`min_count`) |

## Review and revoke

Settings shows the ten most recent tool reads per connection. TraceUX retains up to 100 entries per grant with time, tool name and site ID. It does not store prompts or arguments in this history. Revoking a connection deletes its credentials and history. Data already sent to a provider stays subject to that provider's retention settings.

Grants last 1–90 days and survive dashboard logout. Password changes, role changes and account deletion revoke them. OAuth access tokens last up to one hour. Refresh tokens rotate on each use and reuse of a spent refresh token revokes the connection. Reconnect if this occurs. Personal tokens remain valid until revocation or expiry. All these credentials are stored as hashes.

The switch protects working personal tokens and OAuth connections on the current dashboard domain. OAuth connections stay protected while a refresh token can renew access, even between hourly access tokens. Pending approvals do not lock the switch. Other users’ identities and token details stay private. Once no active tokens remain, any signed-in user can turn off AI connections.

To pause access for everyone, turn off **Allow AI connections** in Settings. This blocks new tool requests, OAuth exchanges and new connections. Users can still review and revoke their own connections. Turning access back on at the same address restores unexpired connections unless they were revoked.
