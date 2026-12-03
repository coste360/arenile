import { mapProblemToForm, useMe, useProblemText, type ApiProblem } from '@arenile/shared/api';
import { Alert, AlertDescription, AlertTitle } from '@arenile/shared/ui/alert';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@arenile/shared/ui/alert-dialog';
import { Button } from '@arenile/shared/ui/button';
import { Field, FieldDescription, FieldLabel } from '@arenile/shared/ui/field';
import { Form } from '@arenile/shared/ui/form';
import { Input } from '@arenile/shared/ui/input';
import { FieldRow, FormSection, OptionSelect, QueryState } from '@arenile/shared/ui/patterns';
import { Spinner } from '@arenile/shared/ui/spinner';
import { Switch } from '@arenile/shared/ui/switch';
import { zodResolver } from '@hookform/resolvers/zod';
import {
  AlertCircleIcon,
  CheckCircle2Icon,
  MailIcon,
  ShieldAlertIcon,
  TriangleAlertIcon,
} from 'lucide-react';
import { useEffect, useId, useState } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import {
  type DesktopConfiguration,
  type DesktopConfigurationUpdate,
  useDesktopConfiguration,
  useReloadWhenServerIsBack,
  useSendTestEmail,
  useUpdateDesktopConfiguration,
} from './api';
import { reloadPage } from './lib';

/** Defaults applied by the core when a value is absent (ADR 0031, spec 24.4). */
const DEFAULT_PORT = { starttls: 587, tls: 465, none: 587 } as const;
const DEFAULT_RETENTION_DAYS = 30;

/** "" or an integer in [min, max] (the field stays a string so it can be emptied). */
function optionalInt(min: number, max: number, message: string) {
  return z
    .string()
    .trim()
    .refine((v) => v === '' || (/^\d+$/.test(v) && Number(v) >= min && Number(v) <= max), message);
}

const configurationSchema = z.object({
  mail: z.object({
    host: z.string().trim().max(253, 'desktop:validation.tooLong'),
    port: optionalInt(1, 65535, 'desktop:validation.mailPort'),
    security: z.enum(['starttls', 'tls', 'none']),
    username: z.string().trim().max(256, 'desktop:validation.tooLong'),
    password: z.string().max(256, 'desktop:validation.tooLong'),
    from: z.string().trim().max(320, 'desktop:validation.tooLong'),
  }),
  advanced: z.object({
    log_level: z.enum(['', 'debug', 'info', 'warn', 'error']),
    session_idle_timeout: z.enum(['', '15m', '1h', '8h', '24h', '168h', '720h']),
    require_totp_for_owners: z.boolean(),
    webhooks_allow_private: z.boolean(),
    webhook_attempt_retention_days: optionalInt(1, 365, 'desktop:validation.retentionDays'),
  }),
});

type ConfigurationValues = z.infer<typeof configurationSchema>;

function toValues(c: DesktopConfiguration): ConfigurationValues {
  return {
    mail: {
      host: c.mail.host ?? '',
      port: c.mail.port != null ? String(c.mail.port) : '',
      security: c.mail.security,
      username: c.mail.username ?? '',
      // Write-only: never returned; empty = keep the saved one.
      password: '',
      from: c.mail.from ?? '',
    },
    advanced: {
      log_level: c.advanced.log_level ?? '',
      session_idle_timeout: c.advanced.session_idle_timeout ?? '',
      require_totp_for_owners: c.advanced.require_totp_for_owners ?? false,
      webhooks_allow_private: c.advanced.webhooks_allow_private ?? false,
      webhook_attempt_retention_days:
        c.advanced.webhook_attempt_retention_days != null
          ? String(c.advanced.webhook_attempt_retention_days)
          : '',
    },
  };
}

/**
 * PUT body: empty optional fields are left out (the core default applies);
 * the password is sent only when typed, or as "" to remove the saved one.
 */
function toUpdate(v: ConfigurationValues, clearPassword: boolean): DesktopConfigurationUpdate {
  const { mail, advanced } = v;
  return {
    mail: {
      security: mail.security,
      ...(mail.host ? { host: mail.host } : {}),
      ...(mail.port ? { port: Number(mail.port) } : {}),
      ...(mail.username ? { username: mail.username } : {}),
      ...(mail.password !== ''
        ? { password: mail.password }
        : clearPassword
          ? { password: '' }
          : {}),
      ...(mail.from ? { from: mail.from } : {}),
    },
    advanced: {
      ...(advanced.log_level ? { log_level: advanced.log_level } : {}),
      ...(advanced.session_idle_timeout
        ? { session_idle_timeout: advanced.session_idle_timeout }
        : {}),
      require_totp_for_owners: advanced.require_totp_for_owners,
      webhooks_allow_private: advanced.webhooks_allow_private,
      ...(advanced.webhook_attempt_retention_days
        ? { webhook_attempt_retention_days: Number(advanced.webhook_attempt_retention_days) }
        : {}),
    },
  };
}

/**
 * Configurazione (ADR 0031): outgoing mail and the few server options that
 * make sense on the PC of the beach. Saving restarts the internal server:
 * a blocking dialog waits for it to answer again, then the page reloads.
 */
export function DesktopConfigurationSection() {
  const configuration = useDesktopConfiguration();
  if (!configuration.data) {
    return (
      <QueryState
        isLoading={configuration.isPending}
        error={configuration.error}
        onRetry={() => void configuration.refetch()}
      />
    );
  }
  return <ConfigurationForm initial={configuration.data} />;
}

function ConfigurationForm({ initial }: { initial: DesktopConfiguration }) {
  const { t } = useTranslation('desktop');
  const update = useUpdateDesktopConfiguration();
  const problemText = useProblemText();
  const [clearPassword, setClearPassword] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const [unmatched, setUnmatched] = useState<string[]>([]);
  const timedOut = useReloadWhenServerIsBack(restarting);
  const form = useForm<ConfigurationValues>({
    resolver: zodResolver(configurationSchema),
    defaultValues: toValues(initial),
  });
  useEffect(() => form.reset(toValues(initial)), [initial, form]);

  const security = useWatch({ control: form.control, name: 'mail.security' });
  const passwordSet = initial.mail.password_set;

  const onSubmit = form.handleSubmit((values) => {
    setUnmatched([]);
    update.mutate(toUpdate(values, clearPassword), {
      onSuccess: () => setRestarting(true),
      onError: (err) => {
        const mapped = mapProblemToForm(err, form.setError, { formKeys: ['mail', 'advanced'] });
        setUnmatched(mapped.unmatched);
      },
    });
  });

  const logLevels = [
    { value: '', label: t('advanced.logLevelDefault') },
    { value: 'debug', label: t('advanced.logLevels.debug') },
    { value: 'info', label: t('advanced.logLevels.info') },
    { value: 'warn', label: t('advanced.logLevels.warn') },
    { value: 'error', label: t('advanced.logLevels.error') },
  ];

  const idleTimeouts = [
    { value: '', label: t('advanced.idleTimeoutDefault') },
    { value: '15m', label: t('advanced.idleTimeouts.15m') },
    { value: '1h', label: t('advanced.idleTimeouts.1h') },
    { value: '8h', label: t('advanced.idleTimeouts.8h') },
    { value: '24h', label: t('advanced.idleTimeouts.24h') },
    { value: '168h', label: t('advanced.idleTimeouts.168h') },
    { value: '720h', label: t('advanced.idleTimeouts.720h') },
  ];

  return (
    <>
      <Form {...form}>
        <form
          onSubmit={onSubmit}
          noValidate
          aria-label={t('configuration.title')}
          className="space-y-6"
        >
          {update.error && (
            <Alert variant="destructive">
              <AlertCircleIcon aria-hidden="true" />
              <AlertTitle>{t('configuration.saveFailed')}</AlertTitle>
              <AlertDescription>
                {unmatched.length > 0 ? (
                  <ul className="list-disc pl-4">
                    {unmatched.map((m) => (
                      <li key={m}>{m}</li>
                    ))}
                  </ul>
                ) : (
                  problemText(update.error)
                )}
              </AlertDescription>
            </Alert>
          )}
          <FormSection title={t('mail.title')} description={t('mail.description')}>
            <FieldRow
              control={form.control}
              name="mail.host"
              label={t('mail.host')}
              description={t('mail.hostHint')}
              optional
            >
              {(field) => (
                <Input
                  spellCheck={false}
                  autoComplete="off"
                  placeholder={t('mail.hostPlaceholder')}
                  {...field}
                />
              )}
            </FieldRow>
            <div className="grid gap-4 sm:grid-cols-2">
              <FieldRow control={form.control} name="mail.security" label={t('mail.security')}>
                {(field) => (
                  <OptionSelect
                    value={field.value}
                    onChange={field.onChange}
                    onBlur={field.onBlur}
                    name={field.name}
                    options={[
                      { value: 'starttls', label: t('mail.securities.starttls') },
                      { value: 'tls', label: t('mail.securities.tls') },
                      { value: 'none', label: t('mail.securities.none') },
                    ]}
                  />
                )}
              </FieldRow>
              <FieldRow
                control={form.control}
                name="mail.port"
                label={t('mail.port')}
                description={t('mail.portHint', { port: DEFAULT_PORT[security] })}
                optional
              >
                {(field) => (
                  <Input
                    inputMode="numeric"
                    autoComplete="off"
                    placeholder={String(DEFAULT_PORT[security])}
                    {...field}
                  />
                )}
              </FieldRow>
            </div>
            {security === 'none' && (
              <Alert variant="warning">
                <ShieldAlertIcon aria-hidden="true" />
                <AlertTitle>{t('mail.noneWarningTitle')}</AlertTitle>
                <AlertDescription>{t('mail.noneWarning')}</AlertDescription>
              </Alert>
            )}
            <div className="grid gap-4 sm:grid-cols-2">
              <FieldRow
                control={form.control}
                name="mail.username"
                label={t('mail.username')}
                optional
              >
                {(field) => <Input spellCheck={false} autoComplete="off" {...field} />}
              </FieldRow>
              <div className="min-w-0 space-y-2">
                <FieldRow
                  control={form.control}
                  name="mail.password"
                  label={t('mail.password')}
                  description={
                    passwordSet && !clearPassword ? t('mail.passwordKeepHint') : undefined
                  }
                  optional
                >
                  {(field) => (
                    <Input
                      type="password"
                      autoComplete="new-password"
                      placeholder={passwordSet && !clearPassword ? t('mail.passwordSaved') : ''}
                      {...field}
                    />
                  )}
                </FieldRow>
                {passwordSet &&
                  (clearPassword ? (
                    <div className="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
                      <span role="status">{t('mail.passwordWillBeRemoved')}</span>
                      <Button
                        variant="link"
                        className="h-auto px-0"
                        onClick={() => setClearPassword(false)}
                      >
                        {t('mail.passwordKeep')}
                      </Button>
                    </div>
                  ) : (
                    <Button variant="outline" onClick={() => setClearPassword(true)}>
                      {t('mail.passwordRemove')}
                    </Button>
                  ))}
              </div>
            </div>
            <FieldRow
              control={form.control}
              name="mail.from"
              label={t('mail.from')}
              description={t('mail.fromHint')}
              optional
            >
              {(field) => (
                <Input spellCheck={false} placeholder={t('mail.fromPlaceholder')} {...field} />
              )}
            </FieldRow>
            <MailTest />
          </FormSection>
          <FormSection
            title={t('advanced.title')}
            description={t('advanced.description')}
            footer={
              <Button type="submit" disabled={update.isPending || restarting}>
                {update.isPending && <Spinner />}
                {t('configuration.save')}
              </Button>
            }
          >
            <FieldRow
              control={form.control}
              name="advanced.session_idle_timeout"
              label={t('advanced.idleTimeout')}
              description={t('advanced.idleTimeoutHint')}
            >
              {(field) => (
                <OptionSelect
                  value={field.value}
                  onChange={field.onChange}
                  onBlur={field.onBlur}
                  name={field.name}
                  options={idleTimeouts}
                />
              )}
            </FieldRow>
            <FieldRow
              control={form.control}
              name="advanced.log_level"
              label={t('advanced.logLevel')}
              description={t('advanced.logLevelHint')}
            >
              {(field) => (
                <OptionSelect
                  value={field.value}
                  onChange={field.onChange}
                  onBlur={field.onBlur}
                  name={field.name}
                  options={logLevels}
                />
              )}
            </FieldRow>
            <FieldRow
              control={form.control}
              name="advanced.require_totp_for_owners"
              label={t('advanced.requireTotp')}
              description={t('advanced.requireTotpHint')}
            >
              {(field) => <Switch checked={field.value} onCheckedChange={field.onChange} />}
            </FieldRow>
            <FieldRow
              control={form.control}
              name="advanced.webhooks_allow_private"
              label={t('advanced.webhooksPrivate')}
              description={t('advanced.webhooksPrivateHint')}
            >
              {(field) => <Switch checked={field.value} onCheckedChange={field.onChange} />}
            </FieldRow>
            <FieldRow
              control={form.control}
              name="advanced.webhook_attempt_retention_days"
              label={t('advanced.retentionDays')}
              description={t('advanced.retentionDaysHint', { days: DEFAULT_RETENTION_DAYS })}
              optional
            >
              {(field) => (
                <Input
                  inputMode="numeric"
                  autoComplete="off"
                  placeholder={String(DEFAULT_RETENTION_DAYS)}
                  {...field}
                />
              )}
            </FieldRow>
            <p className="text-sm text-muted-foreground">{t('configuration.restartNote')}</p>
          </FormSection>
        </form>
      </Form>
      <RestartDialog open={restarting} timedOut={timedOut} />
    </>
  );
}

/** "Invia email di prova": uses the SAVED configuration of the running server. */
function MailTest() {
  const { t } = useTranslation('desktop');
  const id = useId();
  const me = useMe();
  const send = useSendTestEmail();
  const [to, setTo] = useState('');
  const myEmail = me.data?.user?.email ?? '';
  const recipient = to.trim() || myEmail;

  const run = () => {
    if (!send.isPending) send.mutate(to.trim() || undefined);
  };

  const error = send.error;
  return (
    <div className="space-y-3">
      <Field>
        <FieldLabel htmlFor={id}>{t('mail.test.to')}</FieldLabel>
        <div className="flex flex-col gap-2 sm:flex-row">
          <Input
            id={id}
            type="email"
            inputMode="email"
            autoComplete="email"
            placeholder={myEmail}
            value={to}
            onChange={(e) => setTo(e.target.value)}
            onKeyDown={(e) => {
              // The field lives inside the configuration form: Enter sends the test, not the form.
              if (e.key === 'Enter') {
                e.preventDefault();
                run();
              }
            }}
          />
          <Button variant="outline" onClick={run} disabled={send.isPending}>
            {send.isPending ? <Spinner /> : <MailIcon aria-hidden="true" />}
            {t('mail.test.send')}
          </Button>
        </div>
        <FieldDescription>{t('mail.test.hint')}</FieldDescription>
      </Field>
      {send.isSuccess && (
        <Alert variant="success" role="status">
          <CheckCircle2Icon aria-hidden="true" />
          <AlertDescription>
            {recipient ? t('mail.test.sentTo', { to: recipient }) : t('mail.test.sent')}
          </AlertDescription>
        </Alert>
      )}
      {error && <MailTestError error={error} />}
    </div>
  );
}

function MailTestError({ error }: { error: ApiProblem }) {
  const { t } = useTranslation('desktop');
  const problemText = useProblemText();
  const [title, body] =
    error.type === 'mail_not_configured'
      ? [t('mail.test.notConfiguredTitle'), t('mail.test.notConfigured')]
      : error.type === 'mail_test_failed'
        ? [t('mail.test.failedTitle'), error.detail ?? t('mail.test.failedUnknown')]
        : [t('mail.test.failedTitle'), problemText(error)];
  return (
    <Alert variant={error.type === 'mail_not_configured' ? 'warning' : 'destructive'}>
      <TriangleAlertIcon aria-hidden="true" />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription className="break-words">{body}</AlertDescription>
    </Alert>
  );
}

/** Blocking while the internal server restarts; the page reloads when it is back. */
function RestartDialog({ open, timedOut }: { open: boolean; timedOut: boolean }) {
  const { t } = useTranslation('desktop');
  return (
    // No way to dismiss it: the panel is unusable until the server is back.
    <AlertDialog open={open}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="flex items-center gap-2">
            {!timedOut && <Spinner />}
            {timedOut ? t('restart.timeoutTitle') : t('restart.title')}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {timedOut ? t('restart.timeout') : t('restart.description')}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {timedOut && (
          <AlertDialogFooter>
            <AlertDialogAction onClick={reloadPage}>{t('restart.reload')}</AlertDialogAction>
          </AlertDialogFooter>
        )}
      </AlertDialogContent>
    </AlertDialog>
  );
}
