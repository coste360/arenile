/**
 * True when the hostname is the PC itself (127.0.0.0/8, localhost, ::1):
 * only there the desktop launcher can open the recovery page in front of
 * the person asking (ADR 0031). LAN devices use the PC's network address.
 */
export function isLoopbackHost(hostname: string): boolean {
  const host = hostname.trim().toLowerCase().replace(/\.$/, '');
  return (
    host === 'localhost' || host === '::1' || host === '[::1]' || /^127(\.\d{1,3}){3}$/.test(host)
  );
}

/** Whether this browser reaches Arenile on loopback (the PC where it is installed). */
export function browserOnLoopback(): boolean {
  return isLoopbackHost(window.location.hostname);
}
