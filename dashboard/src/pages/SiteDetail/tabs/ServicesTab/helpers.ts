import { LogSeverity, Service } from '../../../../api';
import { fmtTime } from '../../../../lib/format';

export const severityOptions: Array<{ value: LogSeverity; label: string }> = [
  { value: 'debug', label: 'Debug' },
  { value: 'info', label: 'Info' },
  { value: 'warn', label: 'Warnings' },
  { value: 'error', label: 'Errors' },
];

export type ServiceUpdate = Pick<Service, 'name' | 'inherit_severities' | 'severities' | 'browser_logs' | 'browser_origins'>;

/** Splits the comma, space or newline separated origins typed by an admin. */
export function parseOrigins(value: string): string[] {
  return value.split(/[\s,]+/).map((origin) => origin.trim()).filter(Boolean);
}

export function lastUsedLabel(service: Service): string {
  return service.last_used_at ? fmtTime(service.last_used_at) : 'Never';
}

export function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error ? error.message : fallback;
}
