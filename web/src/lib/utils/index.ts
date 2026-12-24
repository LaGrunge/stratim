import { toRaw } from 'vue';

export function debounce<T extends unknown[]>(fn: (...args: T) => void, delay: number): (...args: T) => void {
  let timer: ReturnType<typeof setTimeout>;
  return (...args: T) => {
    clearTimeout(timer);
    timer = setTimeout(fn, delay, ...args);
  };
}

export function deepClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(toRaw(value))) as T;
}

export function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#x27;');
}

/** The fields of now that are not as they were: what is not changed is not sent, and stays inherited. */
export function changedFields<T extends object>(was: T, now: T): Partial<T> {
  return Object.fromEntries(
    Object.entries(now).filter(([key, value]) => JSON.stringify(value) !== JSON.stringify(was[key as keyof T])),
  ) as Partial<T>;
}
