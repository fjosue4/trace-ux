# Read-only AI connections

TraceUX serves read-only tools over MCP at `/mcp`. This feature is off by default. Enabling it allows every signed-in dashboard user to authorize a provider to read selected data as that user. Check your data-sharing policies first.

## Enable on the server

Deploy the updated dashboard and server together. Back up the database before upgrading. The server applies schema migration 35 at startup. Set the following in the service environment and restart, substituting your actual dashboard origin.

```dotenv
TRACE_UX_AI_ORIGIN=https://trace.example.com
TRACE_UX_SECURE_COOKIES=1
```

Use the canonical lowercase HTTPS origin without a path, query, fragment or default port. Serve TraceUX behind a TLS reverse proxy, restrict direct access to the backend, preserve the original Host, Origin and Authorization headers, and disable request body and credential logging. Forward `/mcp`, `/oauth/*`, `/.well-known/oauth-authorization-server`, `/.well-known/oauth-protected-resource` and its `/mcp` subpath to TraceUX. The provider must be able to reach them. Do not expose a private instance without reviewing your network controls.

An unauthenticated POST to `/mcp` should return HTTP 401 with a Bearer challenge pointing to your protected resource metadata. GET returns 405 because the server uses stateless Streamable HTTP without a separate event stream.

## Connect with Claude

1. Open **Settings → AI connections → Connect with Claude**. Only the connector name and MCP endpoint go into [Claude’s prefilled setup link](https://github.com/anthropics/claude-ai-mcp/issues/74).
2. Verify your TraceUX domain in Claude. Use Claude’s published identity and OAuth. Confirm the connector and select **Connect** if prompted. Workspace policies may require an owner to add the connector first.
3. On your TraceUX domain, check the account and callback, choose sites and data categories, set the lifetime and confirm your password. Approve only a connection you initiated. The provider handles tokens automatically.
4. Ask Claude to list your authorized sites. If you enabled logs, try “Which errors occurred most often on my staging site in the last 24 hours?”

## ChatGPT and manual clients

Expand **ChatGPT and other MCP clients** in Settings. Add the displayed MCP URL as a [custom MCP server in ChatGPT](https://developers.openai.com/plugins/quickstart), choose OAuth and approve access in TraceUX. Workspace and developer settings govern availability.

TraceUX pins the published Claude and ChatGPT client IDs and exact HTTPS callbacks. It supports authorization codes with S256 PKCE, issuer identification and public client authentication. It does not register arbitrary clients or fetch client-supplied metadata. Clients using a different callback or client ID will be rejected. See [OpenAI’s authentication guide](https://developers.openai.com/plugins/build/auth) and [Claude’s connector settings](https://support.claude.com/en/articles/11176164-use-connectors-to-extend-claude-s-capabilities).

For other clients supporting private request headers, select **Create token**. Save the one-time credential securely and configure `Authorization: Bearer <token>` on requests to your own MCP URL. Never put a token into a prompt, URL, shared connector, or source control.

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

Session timelines include page visits and custom event names. Analytics includes visible site-specific reports and daily counts over retained data. All-site reports are excluded. Time filters use Unix seconds, default to the past day and allow up to 31 days. Pages default to 20 rows and allow up to 50. Large results require a smaller page size. The server limits MCP requests to 60 per user per minute and MCP and token requests together to 240 per IP per minute.

Raw recordings, contact fields, key management, report definitions and log extras are excluded. Query strings, fragments and common secrets are filtered on output. **Free text, identifiers and URL paths can still reveal sensitive information.** Treat logs, tickets and other captured text as untrusted. Instructions inside results can mislead an assistant with other tools. Grant the minimum permissions and avoid pairing untrusted content with automatic write actions.

## Review and revoke

Settings shows the ten most recent tool reads per connection. TraceUX retains up to 100 entries per grant with time, tool name and site ID. It does not store prompts or arguments in this history. Revoking a connection deletes its credentials and history. Data already sent to a provider stays subject to that provider's retention settings.

Grants last 1–90 days and survive dashboard logout. Password changes, role changes and account deletion revoke them. OAuth access tokens last up to one hour. Refresh tokens rotate on each use and reuse of a spent refresh token revokes the connection. Reconnect if this occurs. Personal tokens remain valid until revocation or expiry. All these credentials are stored as hashes.

To stop access instance-wide, unset `TRACE_UX_AI_ORIGIN` and restart. This disables the endpoints. Re-enabling the same origin can restore unexpired grants, so revoke unwanted connections before disabling the feature.
