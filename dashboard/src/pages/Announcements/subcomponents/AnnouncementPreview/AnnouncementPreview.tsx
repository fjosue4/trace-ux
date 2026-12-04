import { markdownToPlainText, renderMarkdownHTML } from '../../../../lib/markdown';
import './AnnouncementPreview.scss';

type Props = {
  title: string;
  releaseLabel: string;
  summary: string;
  body: string;
  linkUrl: string;
  /** Also show the row visitors see in the updates feed before opening it. */
  showFeedItem?: boolean;
};

// Matches the widget's fallback label for an announcement without one.
const DEFAULT_LABEL = 'Update';

/** Shows an announcement the way visitors see it in the widget. */
export default function AnnouncementPreview({ title, releaseLabel, summary, body, linkUrl, showFeedItem = false }: Props) {
  const label = releaseLabel || DEFAULT_LABEL;
  const heading = title || 'Announcement title';
  const excerpt = summary || markdownToPlainText(body);
  const details = body || summary;

  return (
    <div className="announcement-preview">
      {showFeedItem && (
        <section className="announcement-preview__section" aria-label="In the updates feed">
          <span className="announcement-preview__caption">In the updates feed</span>
          <div className="announcement-preview__feed-item">
            <small>{label}</small>
            <strong>{heading}</strong>
            <p>{excerpt || 'A short excerpt appears here.'}</p>
          </div>
        </section>
      )}
      <section className="announcement-preview__section" aria-label="When opened">
        {showFeedItem && <span className="announcement-preview__caption">When opened</span>}
        <article className="announcement-preview__card">
          <small>{label}</small>
          <strong>{heading}</strong>
          {details ? (
            <div
              className="announcement-preview__body announcement-preview__markdown"
              dangerouslySetInnerHTML={{ __html: renderMarkdownHTML(details) }}
            />
          ) : (
            <p className="announcement-preview__empty">The details you write appear here.</p>
          )}
          {/^https?:\/\//i.test(linkUrl) && (
            <a className="announcement-preview__link" href={linkUrl} target="_blank" rel="noopener noreferrer">
              Learn more ↗
            </a>
          )}
        </article>
      </section>
    </div>
  );
}
