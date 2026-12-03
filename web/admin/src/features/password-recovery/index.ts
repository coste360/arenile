// Public surface of the desktop password recovery (ADR 0031): the router
// imports RecoveryPage lazily; the login page imports the small eager entry
// ./ForgotPassword directly, so the recovery page stays out of its bundle.
export { RecoveryPage } from './RecoveryPage';
