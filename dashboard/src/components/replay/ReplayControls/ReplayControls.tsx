import { Icon } from '../../ui/Icon';
import { Timeline } from './subcomponents/Timeline';
import { SpeedControl } from './subcomponents/SpeedControl';
import { SkipInactive } from './subcomponents/SkipInactive';
import { ReplayControlsProps } from './ReplayControls.types';

const SKIP_MS = 15_000;

export default function ReplayControls({
  currentTime,
  duration,
  isPlaying,
  skipInactive,
  isSkipping,
  speed,
  inactivePeriods,
  isFullscreen,
  playDisabled = false,
  onSeek,
  onSkip,
  onTogglePlay,
  onSpeedChange,
  onToggleSkipInactive,
  onToggleFullscreen,
}: ReplayControlsProps) {
  return (
    <div className="replay-controls" aria-label="Replay controls">
      <Timeline currentTime={currentTime} duration={duration} inactivePeriods={inactivePeriods} onSeek={onSeek} />

      <div className="replay-controls__toolbar">
        <div className="replay-controls__transport">
          <button
            type="button"
            className="replay-control-btn"
            onClick={() => onSkip(-SKIP_MS)}
            aria-label="Rewind 15 seconds"
            title="Rewind 15 seconds"
          >
            <Icon name="rewind15" size={20} />
          </button>

          <button
            type="button"
            className="replay-control-btn replay-control-btn--play"
            onClick={onTogglePlay}
            disabled={playDisabled}
            aria-label={isPlaying ? 'Pause recording' : 'Play recording'}
            title={isPlaying ? 'Pause' : 'Play'}
          >
            <Icon name={isPlaying ? 'pause' : 'play'} size={15} />
          </button>

          <button
            type="button"
            className="replay-control-btn"
            onClick={() => onSkip(SKIP_MS)}
            aria-label="Forward 15 seconds"
            title="Forward 15 seconds"
          >
            <Icon name="forward15" size={20} />
          </button>
        </div>

        <SpeedControl speed={speed} onSpeedChange={onSpeedChange} />

        <SkipInactive skipInactive={skipInactive} isSkipping={isSkipping} onToggle={onToggleSkipInactive} />

        <button
          type="button"
          className="replay-control-btn replay-control-btn--utility"
          onClick={onToggleFullscreen}
          aria-label={isFullscreen ? 'Exit fullscreen' : 'Enter fullscreen'}
          title={isFullscreen ? 'Exit fullscreen' : 'Fullscreen'}
        >
          <Icon name={isFullscreen ? 'minimize' : 'maximize'} size={15} />
        </button>
      </div>
    </div>
  );
}
