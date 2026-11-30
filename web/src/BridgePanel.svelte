<script lang="ts">
  import { onDestroy } from 'svelte';
  import qrcode from 'qrcode-generator';
  import { closeBridgeWindow, getBridge, openBridgeWindow, removeEcosystem } from './api';
  import type { Bridge } from './api';

  interface Props {
    /** The bridge's state, as the page read it. */
    bridge: Bridge;
    /** Called with the bridge's new state. */
    onchange: (bridge: Bridge) => void;
  }

  let { bridge, onchange }: Props = $props();

  let busy = $state(false);
  let problem = $state('');
  let confirmRemove = $state<number | null>(null);

  const ecosystems = $derived(bridge.ecosystems ?? []);
  const windowOpen = $derived(bridge.commissioningWindowOpen === true);

  // While the window is open, an ecosystem may add the bridge at any time:
  // the state is read again every few seconds.
  const poll = setInterval(() => {
    if (windowOpen && !busy) {
      getBridge()
        .then(onchange)
        .catch(() => {
          // Read again at the next tick.
        });
    }
  }, 4000);
  onDestroy(() => clearInterval(poll));

  // The manual code as the apps show it: 1234-567-8901.
  const manual = $derived.by(() => {
    const code = bridge.manualCode ?? '';
    return code.length === 11 ? `${code.slice(0, 4)}-${code.slice(4, 7)}-${code.slice(7)}` : code;
  });

  const qrSvg = $derived.by(() => {
    if (!windowOpen || !bridge.qrCode) {
      return '';
    }
    const qr = qrcode(0, 'M');
    qr.addData(bridge.qrCode, 'Alphanumeric');
    qr.make();
    return qr.createSvgTag({ cellSize: 4, margin: 2, scalable: true });
  });

  async function act(f: () => Promise<unknown>) {
    busy = true;
    problem = '';
    try {
      await f();
      onchange(await getBridge());
    } catch (err) {
      problem = err instanceof Error ? err.message : String(err);
    } finally {
      busy = false;
      confirmRemove = null;
    }
  }
</script>

<section class="card bridge" aria-live="polite">
  <h2>Matter bridge</h2>
  <p class="muted">
    The bridge shows the devices you choose to Google Home, Alexa and other apps, as one bridge with those devices
    under it; the hub relays their commands. Choose the devices on their cards.
  </p>

  {#if ecosystems.length > 0}
    <ul class="ecosystems">
      {#each ecosystems as e (e.index)}
        <li>
          <span>{e.name}{#if e.label}<span class="muted"> · {e.label}</span>{/if}</span>
          {#if confirmRemove === e.index}
            <span class="actions">
              <button class="danger" disabled={busy} onclick={() => act(() => removeEcosystem(e.index))}>Remove</button>
              <button class="quiet" disabled={busy} onclick={() => (confirmRemove = null)}>Cancel</button>
            </span>
          {:else}
            <button class="quiet danger" disabled={busy} onclick={() => (confirmRemove = e.index)}>Remove…</button>
          {/if}
        </li>
      {/each}
    </ul>
    {#if confirmRemove !== null}
      <p class="hint">The app loses the bridge and its devices. Remove the bridge in the app too.</p>
    {/if}
  {/if}

  {#if windowOpen}
    <p>
      {ecosystems.length === 0 ? 'Add the bridge to an app:' : 'Add the bridge to another app:'} add a Matter device in
      the app, and scan this code or enter the setup code. The app asks to confirm adding an uncertified device.
    </p>
    <div class="codes">
      <div class="qr" role="img" aria-label="Matter QR code of the bridge">{@html qrSvg}</div>
      <div>
        <p class="label">Setup code</p>
        <p class="manual">{manual}</p>
      </div>
    </div>
    {#if ecosystems.length > 0}
      <div class="actions">
        <button class="quiet" disabled={busy} onclick={() => act(closeBridgeWindow)}>Close the pairing window</button>
      </div>
    {/if}
  {:else}
    <div class="actions">
      <button disabled={busy} onclick={() => act(openBridgeWindow)}>
        {busy ? 'Opening…' : 'Add to another app…'}
      </button>
    </div>
  {/if}
  {#if problem}<p class="problem">{problem}</p>{/if}
</section>

<style>
  .bridge {
    display: grid;
    gap: 0.6rem;
  }

  h2 {
    margin: 0;
    font-size: 1rem;
  }

  p {
    margin: 0;
  }

  .ecosystems {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 0.4rem;
  }

  .ecosystems li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }

  .codes {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 1rem;
  }

  .qr {
    width: 168px;
    height: 168px;
    padding: 6px;
    background: #fff;
    border-radius: 8px;
    flex: none;
  }

  .qr :global(svg) {
    width: 100%;
    height: 100%;
    display: block;
  }

  .label {
    color: var(--muted);
    font-size: 0.8rem;
  }

  .manual {
    font-family: var(--mono, ui-monospace, monospace);
    font-size: 1.4rem;
    font-weight: 600;
    letter-spacing: 0.04em;
  }

  .hint {
    color: var(--muted);
    font-size: 0.85rem;
  }

  .problem {
    color: var(--danger);
  }
</style>
