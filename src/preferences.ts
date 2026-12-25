import { useCallback, useRef, useState } from 'react';
import { api, type Preferences } from './api';

// Each window keeps its own working selection. Persist only the changed
// fields, in order, so another window can update unrelated settings.
export interface InitialPreferences {
  initial: Preferences;
  initialError?: string;
}

export function usePreferences({ initial, initialError }: InitialPreferences) {
  const [values, setValues] = useState(initial);
  const [error, setError] = useState(initialError);
  const queue = useRef(Promise.resolve());
  const save = useCallback((changes: Preferences) => {
    setValues((current) => ({ ...current, ...changes }));
    queue.current = queue.current.then(async () => {
      try {
        await api.updatePreferences(changes);
        setError(undefined);
      } catch {
        setError('Could not save this preference. Your choice still applies in this window.');
      }
    });
  }, []);
  return { values, save, error };
}

export type UserPreferences = ReturnType<typeof usePreferences>;

export async function loadPreferences(): Promise<InitialPreferences> {
  try {
    return { initial: await api.preferences(), initialError: undefined };
  } catch {
    return { initial: {}, initialError: 'Could not load your preferences. Check the selected model.' };
  }
}
