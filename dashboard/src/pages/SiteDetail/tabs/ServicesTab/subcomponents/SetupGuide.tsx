import { useState } from 'react';
import Button from '../../../../../components/ui/Button';
import { Icon } from '../../../../../components/ui/Icon';

type Example = { id: string; title: string; description: string; code: string };

export function SetupGuide() {
  const [copied, setCopied] = useState<string | null>(null);
  const origin = location.origin;

  const examples: Example[] = [
    {
      id: 'logs',
      title: 'Send logs from a server',
      description: 'Works with any service key.',
      code: `curl -X POST "${origin}/api/logs/ingest" \\
  -H "Content-Type: application/json" \\
  -H "X-TraceUX-Service-Key: $TRACE_UX_SERVICE_KEY" \\
  -d '{"logs":[{"severity":"error","message":"Payment request failed","environment":"production","extra":{"request_id":"req_123","status_code":502}}]}'`,
    },
    {
      id: 'browser',
      title: 'Send logs from a web page',
      description: 'Needs browser logs turned on for the key, and the page origin allowed.',
      code: `fetch("${origin}/api/logs/ingest", {
  method: "POST",
  headers: { "Content-Type": "application/json", "X-TraceUX-Service-Key": TRACE_UX_SERVICE_KEY },
  body: JSON.stringify({ logs: [{ severity: "error", message: "Upload failed", url: location.href, extra: { file: "photo.jpg" } }] })
})`,
    },
    {
      id: 'performance',
      title: 'Send performance',
      description: 'Endpoint timings for the Performance page.',
      code: `curl -X POST "${origin}/api/performance/ingest" \\
  -H "Content-Type: application/json" \\
  -H "X-TraceUX-Service-Key: $TRACE_UX_SERVICE_KEY" \\
  -d '{"observations":[{"environment":"production","version":"1.4.0","endpoint":"GET /orders","duration_ms":184,"status_code":200}]}'`,
    },
  ];

  async function copy(example: Example) {
    try {
      await navigator.clipboard.writeText(example.code);
      setCopied(example.id);
      window.setTimeout(() => setCopied((current) => (current === example.id ? null : current)), 1600);
    } catch {
      setCopied(null);
    }
  }

  return (
    <details className="services-guide">
      <summary>
        <Icon name="code" size={14} /> Setup guide
        <span className="muted small">Server logs, browser logs and performance examples</span>
        <Icon name="chevronDown" size={14} />
      </summary>
      <div className="services-guide__examples">
        {examples.map((example) => (
          <div key={example.id} className="services-guide__example">
            <div className="services-guide__head">
              <div>
                <strong>{example.title}</strong>
                <span className="muted small">{example.description}</span>
              </div>
              <Button variant="ghost" size="sm" onClick={() => copy(example)}>
                <Icon name={copied === example.id ? 'check' : 'copy'} size={13} /> {copied === example.id ? 'Copied' : 'Copy'}
              </Button>
            </div>
            <pre>{example.code}</pre>
          </div>
        ))}
      </div>
    </details>
  );
}
