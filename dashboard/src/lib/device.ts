import type { IconName } from '../components/ui/Icon/Icon.types';

export function deviceIcon(device: string): IconName {
  const d = device.toLowerCase();
  if (d.includes('mobile') || d.includes('phone')) return 'smartphone';
  if (d.includes('tablet')) return 'tablet';
  return 'monitor';
}

/** "Desktop · macOS", skipping whatever is unknown. */
export function deviceDetail(device: string, os: string): string {
  const kind = device ? device.charAt(0).toUpperCase() + device.slice(1) : '';
  return [kind, os].filter(Boolean).join(' · ');
}
