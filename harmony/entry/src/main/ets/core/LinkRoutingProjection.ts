import { BackgroundProjection } from './BackgroundProjection.ts';
import type { ProjectionWorker } from './BackgroundProjection.ts';

const routes = new BackgroundProjection(16);

export function bindLinkRoutingCore(worker: ProjectionWorker | undefined): void { routes.bind(worker); }
export function clearLinkRoutingCore(): void { routes.clear(); }

// MeshPairing has already checked the scheme, authority, port and path. Only the host determines
// this bit. Keep the path, pairing data and all connection and trust decisions out of the replay.
function sharedHost(host: string): boolean {
  if (host.length > 253 || !/^[a-z0-9.-]+$/.test(host)) return false;
  if (/^[0-9.]+$/.test(host)) {
    const parts = host.split('.');
    if (parts.length !== 4 || parts.some(part => !/^(0|[1-9]\d{0,2})$/.test(part) || Number(part) > 255)) return false;
    // Multicast and the metadata ranges have no equivalent pairing class.
    return Number(parts[0]) < 224 && !/^(169\.254|100\.100|168\.63|192\.0)\./.test(host);
  }
  const labels = host.split('.');
  return /^[a-z]+$/.test(labels[labels.length - 1]) && !host.endsWith('.home.arpa') &&
    !/\.(local|lan|internal)$/.test(host) && !labels.includes('metadata') &&
    labels.every(label => !!label && !label.startsWith('xn--'));
}

export function projectedPrivateHost(host: string, pureTS: () => boolean): boolean {
  if (!routes.enabled || !sharedHost(host)) return pureTS();
  const hit = routes.cached(host);
  if (hit) return hit === '"private"';
  const local = pureTS();
  if (routes.canSubmit) routes.read(JSON.stringify({ url: 'https://' + host }), local ? '"private"' : '"public"', host);
  return local;
}
