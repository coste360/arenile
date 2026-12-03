import {
  call,
  queryKeys,
  useApiClient,
  type ApiProblem,
  type components,
} from '@arenile/shared/api';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

export type RecoveryAccount = components['schemas']['DesktopRecoveryAccount'];
export type PasswordRecoveryRequest = components['schemas']['DesktopPasswordRecoveryRequest'];
export type Me = components['schemas']['Me'];

/**
 * Asks the desktop launcher to open the recovery page in front of this PC
 * (ADR 0031). The token never comes back here: the launcher opens
 * /admin/recover#token=... in the app window or the default browser.
 */
export function useRequestPasswordRecovery() {
  const client = useApiClient();
  return useMutation<void, ApiProblem, void>({
    mutationFn: async () => {
      await call(() => client.POST('/api/desktop/v1/password-recovery/request'));
    },
  });
}

/**
 * Active users that the recovery token may reset (does not consume it).
 * The token travels in the body, never in the URL or the query key.
 */
export function useRecoveryAccounts(token: string) {
  const client = useApiClient();
  return useQuery<RecoveryAccount[], ApiProblem>({
    queryKey: ['desktop', 'password-recovery', 'accounts'],
    queryFn: async () => {
      const list = await call(() =>
        client.POST('/api/desktop/v1/password-recovery/accounts', { body: { token } }),
      );
      return list.items;
    },
    enabled: token !== '',
    // A one-time token: a 403 is final, and refetching on focus would only repeat it.
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
    networkMode: 'always',
  });
}

/** Sets the new password; the answer is the signed-in user (session cookies set). */
export function useCompletePasswordRecovery() {
  const client = useApiClient();
  const qc = useQueryClient();
  return useMutation<Me, ApiProblem, PasswordRecoveryRequest>({
    mutationFn: (body) => call(() => client.POST('/api/desktop/v1/password-recovery', { body })),
    onSuccess: (me) => {
      qc.setQueryData(queryKeys.me, me);
    },
  });
}
