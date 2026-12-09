import { useState } from 'react';
import Button from '../../../../../components/ui/Button';
import { Icon } from '../../../../../components/ui/Icon';

/** Shows a freshly issued key once, with a copy button. */
export function KeyReveal({ value }: { value: string }) {
  const [copied, setCopied] = useState(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    } catch {
      setCopied(false);
    }
  }

  return (
    <div className="service-key-reveal">
      <span className="field-hint">Copy it now. The full key is shown only once.</span>
      <div className="service-key-reveal__row">
        <code>{value}</code>
        <Button variant="secondary" size="sm" type="button" onClick={copy}>
          <Icon name={copied ? 'check' : 'copy'} size={13} /> {copied ? 'Copied' : 'Copy'}
        </Button>
      </div>
    </div>
  );
}
