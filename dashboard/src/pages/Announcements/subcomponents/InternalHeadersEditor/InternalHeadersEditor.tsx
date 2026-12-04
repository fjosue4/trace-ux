import Button from '../../../../components/ui/Button';
import { Input } from '../../../../components/ui/fields';
import { AnnouncementHeaderRow } from '../../hooks/useAnnouncementEditor';
import './InternalHeadersEditor.scss';

type Props = {
  rows: AnnouncementHeaderRow[];
  onChange: (index: number, changes: Partial<AnnouncementHeaderRow>) => void;
  onAdd: () => void;
  onRemove: (index: number) => void;
};

/** Edits the key/value metadata delivered to the npm/React onAnnouncement callback. */
export default function InternalHeadersEditor({ rows, onChange, onAdd, onRemove }: Props) {
  return (
    <div className="internal-headers">
      <p className="internal-headers__help">
        Key/value metadata delivered to npm/React’s <code>onAnnouncement</code> callback. Visitors never see it. Do not store secrets here.
      </p>
      {rows.map((header, index) => (
        <div className="internal-headers__row" key={index}>
          <Input
            aria-label={`Internal header ${index + 1} key`}
            value={header.key}
            onChange={(e) => onChange(index, { key: e.currentTarget.value })}
            placeholder="Key (e.g. current_version)"
          />
          <Input
            aria-label={`Internal header ${index + 1} value`}
            value={header.value}
            onChange={(e) => onChange(index, { value: e.currentTarget.value })}
            placeholder="Value (e.g. 0.1.1)"
          />
          {rows.length > 1 && (
            <Button size="sm" variant="ghost" onClick={() => onRemove(index)} aria-label={`Remove internal header ${index + 1}`}>
              Remove
            </Button>
          )}
        </div>
      ))}
      <Button size="sm" variant="secondary" onClick={onAdd}>
        Add key
      </Button>
    </div>
  );
}
