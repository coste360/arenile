import { useLogin } from '@arenile/shared/api';
import { Alert, AlertDescription } from '@arenile/shared/ui/alert';
import { Button } from '@arenile/shared/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@arenile/shared/ui/card';
import { Form } from '@arenile/shared/ui/form';
import { Input } from '@arenile/shared/ui/input';
import { BrandLogo, FieldRow, MadeByCoste360, ThemeToggle } from '@arenile/shared/ui/patterns';
import { Spinner } from '@arenile/shared/ui/spinner';
import { useDocumentTitle } from '@arenile/shared/hooks/use-document-title';
import { zodResolver } from '@hookform/resolvers/zod';
import { AlertCircleIcon } from 'lucide-react';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { OfflineIndicator } from '../components/OfflineIndicator';
import { ForgotPassword } from '../features/password-recovery/ForgotPassword';
import { loginSchema, type LoginValues } from './login.schema';
import { loginErrorKey } from './loginErrors';

export interface LoginPageProps {
  /** Called after a successful login. */
  onSuccess: () => void;
}

export function LoginPage({ onSuccess }: LoginPageProps) {
  const { t } = useTranslation();
  const login = useLogin();
  useDocumentTitle(t('auth.loginTitle'));
  const [needsTotp, setNeedsTotp] = useState(false);
  const form = useForm<LoginValues>({
    resolver: zodResolver(loginSchema),
    defaultValues: { email: '', password: '', totp_code: '' },
  });

  const onSubmit = form.handleSubmit((values) => {
    login.mutate(
      {
        email: values.email,
        password: values.password,
        ...(values.totp_code ? { totp_code: values.totp_code } : {}),
      },
      {
        onSuccess,
        onError: (err) => {
          if (err.type === 'totp_required' || err.type === 'invalid_totp') setNeedsTotp(true);
        },
      },
    );
  });

  const errorKey = login.error ? loginErrorKey(login.error) : null;

  return (
    <main className="relative flex min-h-svh flex-col items-center justify-center gap-6 bg-muted/40 p-6 md:p-10">
      <div className="absolute top-4 right-4 flex items-center gap-2">
        <OfflineIndicator />
        <ThemeToggle />
      </div>
      <div className="flex w-full max-w-sm flex-col gap-6">
        <BrandLogo className="h-20 self-center" />
        <Card className="shadow-lg shadow-primary/5">
          <CardHeader className="text-center">
            <CardTitle>
              <h1 className="text-xl">{t('auth.loginTitle')}</h1>
            </CardTitle>
            <CardDescription>{t('auth.loginSubtitle')}</CardDescription>
          </CardHeader>
          <CardContent>
            <Form {...form}>
              <form
                onSubmit={onSubmit}
                noValidate
                className="grid gap-5"
                aria-label={t('auth.loginTitle')}
              >
                {errorKey && (
                  <Alert variant="destructive">
                    <AlertCircleIcon aria-hidden="true" />
                    <AlertDescription>{t(errorKey)}</AlertDescription>
                  </Alert>
                )}
                <FieldRow control={form.control} name="email" label={t('auth.email')}>
                  {(field) => (
                    <Input type="email" autoComplete="username" inputMode="email" {...field} />
                  )}
                </FieldRow>
                <FieldRow control={form.control} name="password" label={t('auth.password')}>
                  {(field) => <Input type="password" autoComplete="current-password" {...field} />}
                </FieldRow>
                {needsTotp && (
                  <FieldRow
                    control={form.control}
                    name="totp_code"
                    label={t('auth.totpCode')}
                    description={t('auth.totpHint')}
                  >
                    {(field) => (
                      <Input
                        inputMode="numeric"
                        autoComplete="one-time-code"
                        maxLength={6}
                        className="tracking-widest tabular-nums"
                        {...field}
                        value={field.value ?? ''}
                      />
                    )}
                  </FieldRow>
                )}
                <Button type="submit" className="w-full" disabled={login.isPending}>
                  {login.isPending && <Spinner />}
                  {login.isPending ? t('auth.submitting') : t('auth.submit')}
                </Button>
                <ForgotPassword />
              </form>
            </Form>
          </CardContent>
        </Card>
        <p className="text-center text-xs text-balance text-muted-foreground">
          {t('admin.brandTagline')}
        </p>
        <MadeByCoste360 className="self-center" />
      </div>
    </main>
  );
}
