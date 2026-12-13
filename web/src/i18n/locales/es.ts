import { commonEs } from './common';
import { filesEs } from './files';

export const es = {
  ...commonEs,
  ...filesEs,
} as const;

export type TranslationDictionary = Record<keyof typeof es, string>;
