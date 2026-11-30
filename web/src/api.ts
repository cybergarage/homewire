// The hub's HTTP API (/api/v1). Requests are same-origin, so the browser
// sends the session cookie by itself.

export interface Health {
  status: string;
  version: string;
}

export interface Session {
  authRequired: boolean;
  authenticated: boolean;
}

export interface Hub {
  version: string;
  authRequired: boolean;
  /** The hub's fabric, 16 hexadecimal digits. */
  fabricId?: string;
  nodes?: { total: number; online: number };
}

export type NodeStatus = 'connecting' | 'online' | 'offline';

export interface Attribute {
  endpoint: number;
  cluster: number;
  attribute: number;
  /**
   * The value the node reported. An integer beyond 2^53 is a string of
   * decimal digits, an octet string a string of hexadecimal digits, and a
   * structure an object keyed by field number.
   */
  value: unknown;
  /** The Interaction Model status reported in place of a value. */
  status?: number;
  updatedAt: string;
}

export interface MatterNode {
  /** 16 hexadecimal digits. */
  id: string;
  vendorId: number;
  productId: number;
  commissionedAt: string;
  status: NodeStatus;
  error?: string;
  lastReportAt: string;
  attributes: Attribute[];
}

export interface StatusEvent {
  node: string;
  status: NodeStatus;
  error?: string;
}

export interface AttributesEvent {
  node: string;
  /** True when the attributes are the whole state of the node. */
  priming: boolean;
  attributes: Attribute[];
}

export type CommissioningState = 'running' | 'succeeded' | 'failed';

/** Why a commissioning failed. */
export type CommissioningErrorCode =
  | 'not_found'
  | 'wifi_required'
  | 'wifi_failed'
  | 'bluetooth_unavailable'
  | 'not_in_commissioning_mode'
  | 'timeout'
  | 'failed';

/** A stage of a commissioning, in the order they are reached. */
export type CommissioningStage =
  | 'discovering'
  | 'connecting'
  | 'pase'
  | 'attestation'
  | 'credentials'
  | 'network'
  | 'operationalDiscovery'
  | 'case'
  | 'complete';

/** The stage a commissioning has reached. */
export interface CommissioningStep {
  stage: CommissioningStage;
  /** The attempt of discovering, operationalDiscovery and case. */
  attempt: number;
  /** For case, the addresses tried. */
  detail?: string;
}

/** A commissioning started from the hub. It holds no secret. */
export interface Commissioning {
  id: number;
  state: CommissioningState;
  /** True when Wi-Fi credentials were given for a device found over Bluetooth. */
  overBluetooth: boolean;
  startedAt: string;
  finishedAt?: string;
  /** The node the device became, once commissioned. */
  node?: string;
  error?: string;
  errorCode?: CommissioningErrorCode;
  /** The last stage reached; for a failed commissioning, the one it failed at. */
  step?: CommissioningStep;
}

export interface EventHandlers {
  nodes(nodes: MatterNode[]): void;
  status(event: StatusEvent): void;
  attributes(event: AttributesEvent): void;
  /** A node which joined the hub. */
  node(node: MatterNode): void;
  /** The ID of a node which was removed from the hub. */
  removed(id: string): void;
  /** The progress of a commissioning. */
  commissioning(commissioning: Commissioning): void;
  /** The stream is connected (true) or is trying to connect again (false). */
  connection(open: boolean): void;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`/api/v1${path}`, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  let data: unknown = null;
  try {
    data = await res.json();
  } catch {
    // A response without a JSON body is reported by its status below.
  }
  if (!res.ok) {
    const err = (data as { error?: { code?: string; message?: string } } | null)?.error;
    throw new ApiError(res.status, err?.code ?? 'error', err?.message ?? `HTTP ${res.status}`);
  }
  return data as T;
}

export const getHealth = () => request<Health>('GET', '/health');
export const getSession = () => request<Session>('GET', '/session');
export const signIn = (token: string) => request<Session>('POST', '/session', { token });
export const signOut = () => request<Session>('DELETE', '/session');
export const getHub = () => request<Hub>('GET', '/hub');
export const getNodes = () => request<{ nodes: MatterNode[] }>('GET', '/nodes');

/**
 * Opens the stream of node states. The browser connects again by itself when
 * the stream breaks; every connection starts with all the nodes. The returned
 * function closes the stream.
 */
export function openEvents(handlers: EventHandlers): () => void {
  const source = new EventSource('/api/v1/events');
  const on = <T>(name: string, handle: (data: T) => void) => {
    source.addEventListener(name, (event) => {
      handle(JSON.parse((event as MessageEvent<string>).data) as T);
    });
  };
  on<{ nodes: MatterNode[] }>('nodes', (data) => handlers.nodes(data.nodes));
  on<StatusEvent>('status', (data) => handlers.status(data));
  on<AttributesEvent>('attributes', (data) => handlers.attributes(data));
  on<MatterNode>('node', (data) => handlers.node(data));
  on<{ node: string }>('removed', (data) => handlers.removed(data.node));
  on<{ commissioning: Commissioning }>('commissioning', (data) => handlers.commissioning(data.commissioning));
  source.onopen = () => handlers.connection(true);
  source.onerror = () => handlers.connection(false);
  return () => source.close();
}

export interface Command {
  endpoint: number;
  cluster: number;
  command: number;
  /** Field values by name, as the data model names them. */
  fields?: Record<string, number | boolean | string | null>;
}

/**
 * Invokes a command on a node. The new state arrives over the event stream,
 * as any other change does.
 */
export const invoke = (node: string, command: Command) =>
  request<{ ok: boolean }>('POST', `/nodes/${node}/commands`, command);

export interface WiFiCredentials {
  ssid: string;
  password: string;
}

/**
 * Starts commissioning a device with its setup code: the text of its QR
 * code (MT:...) or its manual pairing code. A device which is not on the
 * network yet is found over Bluetooth and needs the Wi-Fi network to join.
 * The progress arrives over the event stream.
 */
export const startCommissioning = (code: string, wifi?: WiFiCredentials) =>
  request<{ commissioning: Commissioning }>('POST', '/commissioning', wifi ? { code, wifi } : { code });

/** The latest commissioning, or null when there has been none. */
export const getCommissioning = () => request<{ commissioning: Commissioning | null }>('GET', '/commissioning');

/** How a node was removed. */
export interface Removal {
  /**
   * True when the device left the hub's fabric. False when only the hub
   * forgot it: the device keeps the fabric until it is reset.
   */
  fromDevice: boolean;
}

/**
 * Removes a node: the device leaves the hub's fabric, and the hub forgets
 * it. With local, a device which is offline or fails to leave is forgotten
 * anyway. The clients are told with a "removed" event.
 */
export const removeNode = (id: string, local = false) =>
  request<Removal>('DELETE', `/nodes/${id}${local ? '?local=true' : ''}`);

/** A commissioning window open on a node, for another app to add it. */
export interface Share {
  /** The 11-digit manual pairing code, as "1234-567-8901". */
  manualCode: string;
  /** The QR code payload, as "MT:…". */
  qrCode: string;
  /** When the window closes. */
  expiresAt: string;
}

/**
 * Opens a commissioning window on a node, for another app or hub (Google
 * Home, Alexa, Apple Home, …) to add it to its own fabric. The codes are
 * answered once; the hub does not keep them.
 */
export const shareNode = (id: string) => request<Share>('POST', `/nodes/${id}/share`);

/** Closes the commissioning window of a node. */
export const stopSharing = (id: string) => request<void>('DELETE', `/nodes/${id}/share`);

/** An ecosystem which added the Matter bridge: a fabric of the bridge. */
export interface Ecosystem {
  index: number;
  vendorId: number;
  /** The ecosystem's name, or "Vendor 0x…" when the hub does not know it. */
  name: string;
  label?: string;
}

/** The state of the Matter bridge (homewire serve -bridge). */
export interface Bridge {
  enabled: boolean;
  port?: number;
  /** Whether an ecosystem can add the bridge now with the codes. */
  commissioningWindowOpen?: boolean;
  manualCode?: string;
  qrCode?: string;
  ecosystems?: Ecosystem[];
  /** The nodes the bridge shows, by ID. */
  exposed?: string[];
}

/** Reads the state of the Matter bridge. */
export const getBridge = () => request<Bridge>('GET', '/bridge');

/** Opens the bridge's pairing window, for another ecosystem to add it. */
export const openBridgeWindow = () => request<Bridge>('POST', '/bridge/window');

/** Closes the bridge's pairing window. */
export const closeBridgeWindow = () => request<void>('DELETE', '/bridge/window');

/** Removes the bridge from an ecosystem; its devices go from that ecosystem. */
export const removeEcosystem = (index: number) => request<void>('DELETE', `/bridge/ecosystems/${index}`);

/** Sets whether the bridge shows a node to the ecosystems. */
export const setExposed = (id: string, exposed: boolean) =>
  request<{ exposed: boolean }>('PUT', `/nodes/${id}/bridge`, { exposed });
