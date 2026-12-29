# Read-only AI connections

TraceUX serves read-only tools over MCP at `/mcp`. This feature is off by default. Enabling it allows every signed-in dashboard user to authorize a provider to read selected data as that user. Check your data-sharing policies first.

## Enable in Settings

1. Sign in as an admin at the public HTTPS address your team uses for TraceUX.
2. Open **Settings → AI connections** and turn on **Allow AI connections**.
3. Check that the Claude and ChatGPT icons appear under **Connect with**, alongside **Create token**. Each user chooses their own sites, permissions and expiry.

TraceUX uses the current dashboard origin and saves it in SQLite. The switch takes effect immediately and survives restarts. Only admins can change it. HTTPS and secure login cookies are required. No terminal configuration is needed on a standard HTTPS installation.

On upgrades, deploy the dashboard and server together. Migration 36 adds the setting. An existing `TRACE_UX_AI_ORIGIN` provides the initial default until an admin saves a choice in Settings. After that, the saved choice takes precedence, including when access is off. To switch domains, turn access off and enable it again from the new dashboard address. Credentials stay bound to their original address.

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
| Sessions | `search_sessions`, `get_session`, `get_session_timeline` |
| Logs | `search_logs`, `get_session_logs`, `get_frequent_errors` |
| Performance | `get_performance` |
| Analytics | `get_analytics`, `list_reports`, `get_report_results` |
| Support | `search_tickets`, `get_ticket` |
| Feedback | `get_feedback` |

Session timelines include page visits and custom event names. Analytics includes visible site-specific reports and daily counts over retained data. All-site reports are excluded. Time filters use Unix seconds, default to the past day and allow up to 31 days. Session searches, summaries, timelines, session logs and daily session analytics default to 10 rows and allow up to 20. These reads run one at a time with a 500 ms cooldown and a bounded queue per server. Other tools default to 20 rows and allow up to 50. Large results require a smaller page size. The server limits MCP requests to 60 per user per minute and MCP and token requests together to 240 per IP per minute.

Raw recordings, contact fields, key management, report definitions and log extras are excluded. Query strings, fragments and common secrets are filtered on output. **Free text, identifiers and URL paths can still reveal sensitive information.** Treat logs, tickets and other captured text as untrusted. Instructions inside results can mislead an assistant with other tools. Grant the minimum permissions and avoid pairing untrusted content with automatic write actions.

## Find a session without downloading a recording

Ask your assistant to start with `search_sessions`. For example, “Find mobile Safari sessions that visited checkout and clicked paynow in the past day. Show the last actions and any browser errors.” The assistant can call the tool with these arguments after selecting a site.

```json
{"site_id": 1, "search": "checkout paynow", "device": "mobile", "browser": "Safari", "limit": 5}
```

Up to four space-separated terms can match different pages, titles, event names and tracking IDs within the same session. Use `user_id` for an exact tracked ID, `os`, `country`, `min_duration_ms`, or `from` and `to` to narrow the results. Results are newest first. Use `offset` to request additional pages. Each summary includes a matching example per term, entry and exit URLs, duration, device information and up to three recent actions. With log access, search also covers the first 256 characters of browser messages and severity, includes error counts and the latest error excerpt, and supports `errors_only: true`.

If needed, request one short `get_session_timeline` page for the selected session. These tools never decompress replay chunks. Full session exports remain a separate dashboard operation. Export preparation is throttled, and downloads share a 2 MiB/s transfer budget with up to four active downloads per server.

## Review and revoke

Settings shows the ten most recent tool reads per connection. TraceUX retains up to 100 entries per grant with time, tool name and site ID. It does not store prompts or arguments in this history. Revoking a connection deletes its credentials and history. Data already sent to a provider stays subject to that provider's retention settings.

Grants last 1–90 days and survive dashboard logout. Password changes, role changes and account deletion revoke them. OAuth access tokens last up to one hour. Refresh tokens rotate on each use and reuse of a spent refresh token revokes the connection. Reconnect if this occurs. Personal tokens remain valid until revocation or expiry. All these credentials are stored as hashes.

To pause access for everyone, turn off **Allow AI connections** in Settings. This blocks new tool requests, OAuth exchanges and new connections. Users can still review and revoke their own connections. Turning access back on at the same address restores unexpired connections unless they were revoked.
