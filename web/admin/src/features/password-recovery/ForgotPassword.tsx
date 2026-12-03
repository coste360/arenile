import { ApiProblem } from '@arenile/shared/api';
import { Alert, AlertDescription, AlertTitle } from '@arenile/shared/ui/alert';
import { Button } from '@arenile/shared/ui/button';
import { Spinner } from '@arenile/shared/ui/spinner';
import { AlertCircleIcon, CheckCircle2Icon, MonitorIcon } from 'lucide-react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useIsDesktopEdition } from '../../lib/meta';
import { useRequestPasswordRecovery } from './api';
import { browserOnLoopback } from './loopback';

/**
 * "Password dimenticata?" under the login form (ADR 0031), desktop edition
 * only (nothing while /meta loads, so the server login never changes). On
 * the PC itself it asks the launcher to open the recovery page; from a LAN
 * device it explains that the reset happens on the PC where Arenile runs.
 */
export function ForgotPassword() {
  const desktop = useIsDesktopEdition();
  if (!desktop) return null;
  return <ForgotPasswordAction />;
}

function ForgotPasswordAction() {
  const { t } = useTranslation('passwordRecovery');
  const [onLoopback] = useState(browserOnLoopback);
  const [explained, setExplained] = useState(false);
  const request = useRequestPasswordRecovery();

  const onClick = () => {
    if (onLoopback) request.mutate();
    else setExplained(true);
  };

  const error = request.error;
  const errorKey =
    error instanceof ApiProblem
      ? error.type === 'rate_limited'
        ? 'forgot.tooSoon'
        : error.type === 'loopback_required'
          ? null
          : error.isNetworkError
            ? 'forgot.network'
            : 'forgot.failed'
      : null;
  const showLanHelp =
    explained || (error instanceof ApiProblem && error.type === 'loopback_required');

  return (
    <div className="grid gap-3">
      <Button
        variant="link"
        className="justify-self-center"
        onClick={onClick}
        disabled={request.isPending}
        aria-expanded={onLoopback ? undefined : explained}
      >
        {request.isPending && <Spinner />}
        {t('forgot.action')}
      </Button>
      {request.isSuccess && (
        <Alert variant="success" role="status">
          <CheckCircle2Icon aria-hidden="true" />
          <AlertTitle>{t('forgot.openedTitle')}</AlertTitle>
          <AlertDescription>{t('forgot.opened')}</AlertDescription>
        </Alert>
      )}
      {errorKey && (
        <Alert variant={errorKey === 'forgot.tooSoon' ? 'warning' : 'destructive'}>
          <AlertCircleIcon aria-hidden="true" />
          <AlertDescription>{t(errorKey)}</AlertDescription>
        </Alert>
      )}
      {showLanHelp && (
        <Alert role="status">
          <MonitorIcon aria-hidden="true" />
          <AlertTitle>{t('forgot.lanTitle')}</AlertTitle>
          <AlertDescription>{t('forgot.lan')}</AlertDescription>
        </Alert>
      )}
    </div>
  );
}
