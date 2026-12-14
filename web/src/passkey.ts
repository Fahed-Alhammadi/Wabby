// Passkeys in the browser (WebAuthn). The server sends and reads the standard JSON form; the
// conversion to and from bytes is done here by hand, so it also works in browsers and password
// managers that lack the newer toJSON helpers.

const bytes = (s: string) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0))
const text = (b: ArrayBuffer | null | undefined) => {
  if (!b) return undefined
  let s = ''
  for (const v of new Uint8Array(b)) s += String.fromCharCode(v)
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

/** Why this browser cannot use passkeys at this address, or null when it can. */
export function passkeyProblem(): string | null {
  if (!window.isSecureContext) return 'Passkeys need HTTPS. Open the console through a website with HTTPS, by a name and not by IP address.'
  if (typeof window.PublicKeyCredential !== 'function' || !navigator.credentials) return 'This browser does not support passkeys.'
  if (/^[\d.]+$|:/.test(window.location.hostname)) return 'Passkeys do not work when the console is opened by IP address. Open it by a name, over HTTPS.'
  return null
}

type Descriptor = { id: string; type: 'public-key'; transports?: AuthenticatorTransport[] }
const descriptors = (list?: Descriptor[]) => list?.map((d) => ({ ...d, id: bytes(d.id) }))

function common(c: PublicKeyCredential) {
  return { id: c.id, rawId: text(c.rawId), type: c.type, authenticatorAttachment: c.authenticatorAttachment ?? undefined, clientExtensionResults: c.getClientExtensionResults() }
}

/** Asks the device to make a passkey. Returns what the server needs to store it. */
export async function createPasskey(options: any) {
  const publicKey = { ...options, challenge: bytes(options.challenge), user: { ...options.user, id: bytes(options.user.id) }, excludeCredentials: descriptors(options.excludeCredentials) }
  const c = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null
  if (!c) throw new DOMException('No passkey was made.', 'NotAllowedError')
  const r = c.response as AuthenticatorAttestationResponse
  return { ...common(c), response: { clientDataJSON: text(r.clientDataJSON), attestationObject: text(r.attestationObject), transports: r.getTransports?.() ?? [] } }
}

/** Asks the device for a passkey of this address. Returns the signed answer. */
export async function getPasskey(options: any) {
  const publicKey = { ...options, challenge: bytes(options.challenge), allowCredentials: descriptors(options.allowCredentials) }
  const c = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null
  if (!c) throw new DOMException('No passkey was chosen.', 'NotAllowedError')
  const r = c.response as AuthenticatorAssertionResponse
  return { ...common(c), response: { clientDataJSON: text(r.clientDataJSON), authenticatorData: text(r.authenticatorData), signature: text(r.signature), userHandle: text(r.userHandle) } }
}

/** A sentence for an error of the browser. Null when the person just closed the prompt. */
export function passkeyError(e: unknown): string | null {
  const name = (e as { name?: string })?.name
  if (name === 'NotAllowedError' || name === 'AbortError') return null
  if (name === 'InvalidStateError') return 'This device already has a passkey for your account.'
  if (name === 'SecurityError') return 'The browser refused: passkeys work only over HTTPS, at the address they were made for.'
  return (e as Error)?.message || 'The passkey could not be used.'
}
