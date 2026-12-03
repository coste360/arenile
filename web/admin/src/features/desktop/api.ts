import {
  call,
  shouldRetry,
  useApiClient,
  type ApiProblem,
  type components,
} from '@arenile/shared/api';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { reloadPage } from './lib';

export type DesktopSettings = components['schemas']['DesktopSettings'];
export type DesktopBackup = components['schemas']['DesktopBackup'];
export type DesktopBackupList = components['schemas']['DesktopBackupList'];
export type DesktopRestoreScheduled = components['schemas']['DesktopRestoreScheduled'];
export type DesktopConfiguration = components['schemas']['DesktopConfiguration'];
export type DesktopConfigurationUpdate = components['schemas']['DesktopConfigurationUpdate'];
export type DesktopMailSecurity = components['schemas']['DesktopMailSecurity'];
export type DesktopLogLevel = NonNullable<
  components['schemas']['DesktopAdvancedConfiguration']['log_level']
>;

export const desktopKeys = {
  settings: ['desktop', 'settings'] as const,
  backups: ['desktop', 'backups'] as const,
  configuration: ['desktop', 'configuration'] as const,
};

/** Desktop app settings (GET /api/desktop/v1/settings, owner, loopback). */
export function useDesktopSettings() {
  const client = useApiClient();
  return useQuery<DesktopSettings, ApiProblem>({
    queryKey: desktopKeys.settings,
    queryFn: () => call(() => client.GET('/api/desktop/v1/settings')),
    retry: shouldRetry,
  });
}

export function useUpdateDesktopSettings() {
  const client = useApiClient();
  const qc = useQueryClient();
  return useMutation<DesktopSettings, ApiProblem, DesktopSettings>({
    mutationFn: (body) => call(() => client.PUT('/api/desktop/v1/settings', { body })),
    onSuccess: (s) => {
      qc.setQueryData(desktopKeys.settings, s);
      // The backup folder or the LAN mode may have changed.
      void qc.invalidateQueries({ queryKey: desktopKeys.backups });
      void qc.invalidateQueries({ queryKey: ['instance', 'meta'] });
      // The update check may have been switched (ADR 0025).
      void qc.invalidateQueries({ queryKey: ['instance', 'update'] });
    },
  });
}

/** Backups in the backup folder, newest first. */
export function useDesktopBackups() {
  const client = useApiClient();
  return useQuery<DesktopBackupList, ApiProblem>({
    queryKey: desktopKeys.backups,
    queryFn: () => call(() => client.GET('/api/desktop/v1/backups')),
    retry: shouldRetry,
  });
}

export function useCreateDesktopBackup() {
  const client = useApiClient();
  const qc = useQueryClient();
  return useMutation<DesktopBackup, ApiProblem, void>({
    mutationFn: () => call(() => client.POST('/api/desktop/v1/backups')),
    onSuccess: () => void qc.invalidateQueries({ queryKey: desktopKeys.backups }),
  });
}

export function useRestoreDesktopBackup() {
  const client = useApiClient();
  return useMutation<DesktopRestoreScheduled, ApiProblem, string>({
    mutationFn: (backupName) =>
      call(() =>
        client.POST('/api/desktop/v1/backups/{backupName}/restore', {
          params: { path: { backupName } },
        }),
      ),
  });
}

/** Outgoing mail and advanced options (GET /api/desktop/v1/configuration, ADR 0031). */
export function useDesktopConfiguration() {
  const client = useApiClient();
  return useQuery<DesktopConfiguration, ApiProblem>({
    queryKey: desktopKeys.configuration,
    queryFn: () => call(() => client.GET('/api/desktop/v1/configuration')),
    retry: shouldRetry,
  });
}

/** Saves the configuration: the launcher answers 202 and restarts the internal server. */
export function useUpdateDesktopConfiguration() {
  const client = useApiClient();
  return useMutation<DesktopConfiguration, ApiProblem, DesktopConfigurationUpdate>({
    mutationFn: (body) => call(() => client.PUT('/api/desktop/v1/configuration', { body })),
  });
}

/** Sends a test email with the saved configuration (`to` absent = the signed-in user). */
export function useSendTestEmail() {
  const client = useApiClient();
  return useMutation<void, ApiProblem, string | undefined>({
    mutationFn: async (to) => {
      await call(() =>
        client.POST('/api/desktop/v1/configuration/mail-test', { body: to ? { to } : {} }),
      );
    },
  });
}

/** How long a restart may take before the panel gives up waiting. */
export const RESTART_TIMEOUT_MS = 60_000;

/**
 * After a restore or a configuration change the launcher restarts the
 * internal server: wait for it to answer again (GET /meta, every second)
 * and reload the panel. Returns true when the server did not come back
 * within `timeoutMs` (polling stops; the caller shows the error).
 */
export function useReloadWhenServerIsBack(
  active: boolean,
  reload: () => void = reloadPage,
  timeoutMs: number = RESTART_TIMEOUT_MS,
): boolean {
  const client = useApiClient();
  const [timedOut, setTimedOut] = useState(false);
  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async (attempt: number) => {
      if (cancelled) return;
      try {
        await call(() => client.GET('/api/admin/v1/meta'));
        if (attempt > 0 && !cancelled) {
          cancelled = true;
          clearTimeout(deadline);
          reload();
          return;
        }
      } catch {
        // Server restarting: try again.
      }
      if (!cancelled) timer = setTimeout(() => void poll(attempt + 1), 1000);
    };
    // The first answer may still come from the old server: start after a pause.
    timer = setTimeout(() => void poll(0), 1500);
    const deadline = setTimeout(() => {
      cancelled = true;
      clearTimeout(timer);
      setTimedOut(true);
    }, timeoutMs);
    return () => {
      cancelled = true;
      clearTimeout(timer);
      clearTimeout(deadline);
    };
  }, [active, client, reload, timeoutMs]);
  return timedOut;
}
