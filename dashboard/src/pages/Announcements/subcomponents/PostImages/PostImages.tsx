import classNames from 'classnames';
import { canResize, IMAGE_SIZES, ImageSize, MarkdownImage } from '../../../../lib/markdownEdit';
import Button from '../../../../components/ui/Button';
import './PostImages.scss';

type Props = {
  images: MarkdownImage[];
  onResize: (image: MarkdownImage, size: ImageSize) => void;
  onAltChange: (image: MarkdownImage, alt: string) => void;
  onRemove: (image: MarkdownImage) => void;
};

const SIZE_LABELS: Record<ImageSize, string> = { small: 'Small', medium: 'Medium', full: 'Full width' };

/** Lists the images in a post with their display size, alt text and a remove action. */
export default function PostImages({ images, onResize, onAltChange, onRemove }: Props) {
  if (!images.length) return null;
  return (
    <section className="post-images" aria-label="Images in this post">
      <span className="post-images__title">Images in this post</span>
      <ul>
        {images.map((image, index) => (
          <li className="post-images__item" key={`${index}-${image.src}`}>
            <img className="post-images__thumb" src={image.src} alt="" loading="lazy" />
            <div className="post-images__controls">
              <label className="post-images__alt">
                <span>Alt text</span>
                <input
                  className="field-control"
                  value={image.alt}
                  placeholder="Describe the image for screen readers"
                  onChange={(e) => onAltChange(image, e.currentTarget.value)}
                />
              </label>
              <div className="post-images__row">
                {canResize(image.src) ? (
                  <div className="post-images__sizes" role="group" aria-label={`Size of image ${index + 1}`}>
                    {IMAGE_SIZES.map((size) => (
                      <button
                        key={size}
                        type="button"
                        className={classNames('post-images__size', image.size === size && 'is-active')}
                        aria-pressed={image.size === size}
                        onClick={() => onResize(image, size)}
                      >
                        {SIZE_LABELS[size]}
                      </button>
                    ))}
                  </div>
                ) : (
                  <span className="post-images__note">Shown at its original size</span>
                )}
                <Button size="sm" variant="dangerGhost" onClick={() => onRemove(image)} aria-label={`Remove image ${index + 1}`}>
                  Remove
                </Button>
              </div>
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}
