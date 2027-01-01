import {useEffect, useState} from 'react';
import {bootstrap} from './bootstrap';

// Keep choices across component remounts even when the browser denies writes.
const unsaved = new Map<string, string | null>();

function read(key: string) {
  if (unsaved.has(key)) return unsaved.get(key);
  try { return localStorage.getItem(key); }
  catch { return null; }
}

function write(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
    unsaved.delete(key);
  } catch { unsaved.set(key, value); }
}

export function onRunPreferenceChange(key: string, update: () => void) {
  const sync = (event: StorageEvent) => {
    if (event.key === key || event.key === null) {
      unsaved.delete(key);
      update();
    }
  };
  addEventListener('storage', sync);
  return () => removeEventListener('storage', sync);
}

export const readRunFlag = (key: string) => read(key) === bootstrap.token;
export const writeRunFlag = (key: string, value: boolean) => write(key, value ? bootstrap.token : null);

export function useRunToggle(key: string) {
  const [value, setValue] = useState(() => readRunFlag(key));
  useEffect(() => onRunPreferenceChange(key, () => setValue(readRunFlag(key))), [key]);
  const toggle = () => {
    setValue(!value);
    writeRunFlag(key, !value);
  };
  return [value, toggle] as const;
}

export function runNumber(key: string, field: string, min: number, max: number) {
  return {
    key,
    read() {
      try {
        const saved = JSON.parse(read(key) ?? 'null');
        const value = saved?.[field];
        if (saved?.run === bootstrap.token && typeof value === 'number' && value >= min && value <= max) return value;
      } catch { /* Ignore malformed browser data. */ }
    },
    write(value: number) {
      write(key, JSON.stringify({run: bootstrap.token, [field]: value}));
    },
  };
}
