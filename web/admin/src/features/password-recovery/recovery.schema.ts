import { z } from 'zod';
import { MIN_PASSWORD_LENGTH } from '../first-run/firstRun.schema';
import type { RecoveryAccount } from './api';

/** Recovery form; messages are `passwordRecovery:` i18n keys (same rules as the first run). */
export const recoverySchema = z
  .object({
    user_id: z.string().min(1, 'passwordRecovery:validation.userRequired'),
    password: z
      .string()
      .min(MIN_PASSWORD_LENGTH, 'passwordRecovery:validation.passwordTooShort')
      .max(1024, 'passwordRecovery:validation.tooLong'),
    password_confirm: z.string(),
  })
  .refine((v) => v.password === v.password_confirm, {
    path: ['password_confirm'],
    message: 'passwordRecovery:validation.passwordMismatch',
  });

export type RecoveryValues = z.infer<typeof recoverySchema>;

/** Owners first, then by name (the owner is usually the one who forgot). */
export function sortAccounts(accounts: readonly RecoveryAccount[]): RecoveryAccount[] {
  return [...accounts].sort(
    (a, b) => Number(b.owner) - Number(a.owner) || a.name.localeCompare(b.name, 'it'),
  );
}
