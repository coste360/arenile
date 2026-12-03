import { ApiProblem, mapProblemToForm } from '@arenile/shared/api';
import { Alert, AlertDescription, AlertTitle } from '@arenile/shared/ui/alert';
import { Badge } from '@arenile/shared/ui/badge';
import { Button } from '@arenile/shared/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@arenile/shared/ui/card';
import {
  FieldContent,
  FieldDescription,
  FieldLabel,
  FieldTitle,
  Field as UiField,
} from '@arenile/shared/ui/field';
import { Form } from '@arenile/shared/ui/form';
import { Input } from '@arenile/shared/ui/input';
import {
  BrandLogo,
  FieldRow,
  MadeByCoste360,
  QueryState,
  ThemeToggle,
} from '@arenile/shared/ui/patterns';
import { RadioGroup, RadioGroupItem } from '@arenile/shared/ui/radio-group';
import { Spinner } from '@arenile/shared/ui/spinner';
import { useDocumentTitle } from '@arenile/shared/hooks/use-document-title';
import { zodResolver } from '@hookform/resolvers/zod';
import { Link, useLocation, useNavigate } from '@tanstack/react-router';
import { AlertCircleIcon, KeyRoundIcon } from 'lucide-react';
import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { tokenFromHash } from '../first-run/firstRun.schema';
import { useCompletePasswordRecovery, useRecoveryAccounts, type RecoveryAccount } from './api';
import { recoverySchema, sortAccounts, type RecoveryValues } from './recovery.schema';

/** Shell of the page: same look as the login and first-run pages, outside the app shell. */
function RecoveryShell({ children }: { children: ReactNode }) {
  return (
    <main className="relative flex min-h-svh flex-col items-center justify-center gap-6 bg-muted/40 p-6 md:p-10">
      <div className="absolute top-4 right-4">
        <ThemeToggle />
      </div>
      <div className="flex w-full max-w-md flex-col gap-6">
        <BrandLogo className="h-20 self-center" />
        {children}
        <MadeByCoste360 className="self-center" />
      </div>
    </main>
  );
}

/** A link that cannot be used (missing, expired, already used): how to get a new one. */
function LinkProblem({ titleKey, bodyKey }: { titleKey: string; bodyKey: string }) {
  const { t } = useTranslation('passwordRecovery');
  return (
    <Alert variant="destructive">
      <AlertCircleIcon aria-hidden="true" />
      <AlertTitle>{t(titleKey)}</AlertTitle>
      <AlertDescription>
        <p>{t(bodyKey)}</p>
        <Button asChild variant="outline" className="mt-2">
          <Link to="/login">{t('backToLogin')}</Link>
        </Button>
      </AlertDescription>
    </Alert>
  );
}

function isTokenInvalid(error: unknown): boolean {
  return error instanceof ApiProblem && error.type === 'recovery_token_invalid';
}

/**
 * Password recovery on the desktop edition (ADR 0031): the launcher opens
 * /admin/recover#token=<one-time token> in front of the PC. The token is
 * read from the fragment and dropped from the address bar; the person picks
 * the user and the new password, then is signed in and goes to the panel.
 */
export function RecoveryPage() {
  const { t } = useTranslation('passwordRecovery');
  useDocumentTitle(t('title'));
  const location = useLocation();
  const navigate = useNavigate();
  const [token] = useState(() => tokenFromHash(location.hash));
  const accounts = useRecoveryAccounts(token);

  // Drop the token from the address bar (history, bookmarks, screenshots).
  useEffect(() => {
    if (location.hash) void navigate({ to: '/recover', replace: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, on mount
  }, []);

  let content: ReactNode;
  if (!token) {
    content = <LinkProblem titleKey="errors.noTokenTitle" bodyKey="errors.noToken" />;
  } else if (isTokenInvalid(accounts.error)) {
    content = <LinkProblem titleKey="errors.tokenInvalidTitle" bodyKey="errors.tokenInvalid" />;
  } else if (!accounts.data) {
    content = (
      <QueryState
        isLoading={accounts.isPending}
        error={accounts.error}
        onRetry={() => void accounts.refetch()}
      />
    );
  } else if (accounts.data.length === 0) {
    content = (
      <Alert>
        <AlertCircleIcon aria-hidden="true" />
        <AlertDescription>{t('errors.noAccounts')}</AlertDescription>
      </Alert>
    );
  } else {
    content = <RecoveryForm token={token} accounts={accounts.data} />;
  }

  return <RecoveryShell>{content}</RecoveryShell>;
}

function RecoveryForm({ token, accounts }: { token: string; accounts: RecoveryAccount[] }) {
  const { t } = useTranslation('passwordRecovery');
  const navigate = useNavigate();
  const complete = useCompletePasswordRecovery();
  const sorted = useMemo(() => sortAccounts(accounts), [accounts]);
  const form = useForm<RecoveryValues>({
    resolver: zodResolver(recoverySchema),
    defaultValues: {
      user_id: sorted.length === 1 ? sorted[0]!.id : '',
      password: '',
      password_confirm: '',
    },
  });

  const onSubmit = form.handleSubmit((values) => {
    complete.mutate(
      { token, user_id: values.user_id, password: values.password },
      {
        onSuccess: () => void navigate({ to: '/oggi' }),
        onError: (err) => {
          mapProblemToForm(err, form.setError, { formKeys: ['user_id', 'password'] });
        },
      },
    );
  });

  const error = complete.error;
  if (isTokenInvalid(error)) {
    return <LinkProblem titleKey="errors.tokenInvalidTitle" bodyKey="errors.tokenInvalid" />;
  }
  const alertKey =
    error instanceof ApiProblem && error.type !== 'validation_failed'
      ? error.isNetworkError
        ? 'errors.network'
        : 'errors.generic'
      : null;

  return (
    <Card className="shadow-lg shadow-primary/5">
      <CardHeader className="text-center">
        <CardTitle>
          <h1 className="text-xl">{t('title')}</h1>
        </CardTitle>
        <CardDescription>{t('description')}</CardDescription>
      </CardHeader>
      <CardContent>
        <Form {...form}>
          <form onSubmit={onSubmit} noValidate className="grid gap-5" aria-label={t('title')}>
            {alertKey && (
              <Alert variant="destructive">
                <AlertCircleIcon aria-hidden="true" />
                <AlertDescription>{t(alertKey)}</AlertDescription>
              </Alert>
            )}
            <FieldRow control={form.control} name="user_id" label={t('fields.user')}>
              {(field) => (
                <RadioGroup
                  value={field.value}
                  onValueChange={field.onChange}
                  name={field.name}
                  aria-label={t('fields.user')}
                  className="grid gap-2"
                >
                  {sorted.map((a) => (
                    <FieldLabel key={a.id} htmlFor={`recover-${a.id}`}>
                      <UiField orientation="horizontal" className="items-start">
                        <FieldContent className="min-w-0">
                          <FieldTitle className="flex flex-wrap items-center gap-2">
                            {a.name}
                            {a.owner && <Badge variant="secondary">{t('owner')}</Badge>}
                          </FieldTitle>
                          <FieldDescription className="break-all">{a.email}</FieldDescription>
                        </FieldContent>
                        <RadioGroupItem value={a.id} id={`recover-${a.id}`} />
                      </UiField>
                    </FieldLabel>
                  ))}
                </RadioGroup>
              )}
            </FieldRow>
            <FieldRow
              control={form.control}
              name="password"
              label={t('fields.password')}
              description={t('fields.passwordHint')}
            >
              {(field) => <Input type="password" autoComplete="new-password" {...field} />}
            </FieldRow>
            <FieldRow
              control={form.control}
              name="password_confirm"
              label={t('fields.passwordConfirm')}
            >
              {(field) => <Input type="password" autoComplete="new-password" {...field} />}
            </FieldRow>
            <Button type="submit" className="w-full" disabled={complete.isPending}>
              {complete.isPending ? <Spinner /> : <KeyRoundIcon aria-hidden="true" />}
              {complete.isPending ? t('submitting') : t('submit')}
            </Button>
          </form>
        </Form>
      </CardContent>
    </Card>
  );
}
