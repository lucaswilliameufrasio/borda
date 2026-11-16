import { expect, it } from 'vitest';
import { deviceStateFromSnapshot, loadDevice, loadRouter } from '../../src/lib/routers/reading';
import { parseSnapshot } from '../../src/lib/routers/parse';
import type { RouterSummary } from '../../src/lib/routers/model';

const routerBody = JSON.stringify({
	id: 'edge',
	name: 'Casa',
	host: '192.0.2.1',
	ssh_port: 22,
	vault_kind: 'ciphera',
});

const snapshotBody = JSON.stringify({
	router_id: 'edge',
	name: 'Casa',
	session: 'connected',
	active_route: { gateway: '192.0.2.1', interface_name: 'ether1', distance: 1 },
	routes: [{ gateway: '192.0.2.1', active: true, distance: 1, interface_name: 'ether1' }],
	forward_rules: [],
	leases: [],
	devices: [{ id: 'aabbccddeeff', mac: 'AA:BB:CC:DD:EE:FF', address: '192.0.2.20', name: 'phone' }],
});

function requestUrl(input: RequestInfo | URL): string {
	if (typeof input === 'string') {
		return input;
	}
	if (input instanceof URL) {
		return input.href;
	}
	return input.url;
}

function deferredFetch(): {
	fetch: (input: RequestInfo | URL) => Promise<Response>;
	releaseSnapshot: () => void;
	snapshotStarted: () => boolean;
} {
	let release: () => void = () => {};
	const gate = new Promise<void>((resolve) => {
		release = resolve;
	});
	let sawSnapshot = false;
	const fetch = async (input: RequestInfo | URL) => {
		if (requestUrl(input).endsWith('/snapshot')) {
			sawSnapshot = true;
			await gate;
			return new Response(snapshotBody, { status: 200, headers: { 'content-type': 'application/json' } });
		}
		return new Response(routerBody, { status: 200, headers: { 'content-type': 'application/json' } });
	};
	return {
		fetch,
		releaseSnapshot: release,
		snapshotStarted: () => sawSnapshot,
	};
}

it('Should show the router before the reading finishes', async () => {
	const pending = deferredFetch();
	const loaded = await loadRouter(pending.fetch, 'edge');
	expect(loaded.type).toBe('ready');
	if (loaded.type !== 'ready') {
		return;
	}
	expect(pending.snapshotStarted()).toBe(true);
	let settled = false;
	const reading = loaded.reading.then((view) => {
		settled = true;
		return view;
	});
	await Promise.resolve();
	expect(settled).toBe(false);
	pending.releaseSnapshot();
	const view = await reading;
	expect(view.type).toBe('connected');
});

it('Should open a device page before the reading finishes', async () => {
	const pending = deferredFetch();
	const loaded = await loadDevice(pending.fetch, 'edge', 'aabbccddeeff');
	expect(loaded.type).toBe('pending');
	if (loaded.type !== 'pending') {
		return;
	}
	let settled = false;
	const reading = loaded.reading.then((state) => {
		settled = true;
		return state;
	});
	await Promise.resolve();
	expect(settled).toBe(false);
	pending.releaseSnapshot();
	const state = await reading;
	expect(state.type).toBe('ready');
	if (state.type === 'ready') {
		expect(state.device.name).toBe('phone');
	}
});

it('Should skip the reading when the device address is not a mac', async () => {
	let sawSnapshot = false;
	const fetch = async (input: RequestInfo | URL) => {
		if (requestUrl(input).endsWith('/snapshot')) {
			sawSnapshot = true;
		}
		return new Response(routerBody, { status: 200, headers: { 'content-type': 'application/json' } });
	};
	const loaded = await loadDevice(fetch, 'edge', 'not-a-mac');
	expect(sawSnapshot).toBe(false);
	expect(loaded.type).toBe('missing');
});

it('Should keep a missing device off the portrait', () => {
	const router: RouterSummary = {
		id: 'edge',
		name: 'Casa',
		host: '192.0.2.1',
		sshPort: 22,
		vaultKind: 'ciphera',
	};
	const snapshot = parseSnapshot({
		router_id: 'edge',
		name: 'Casa',
		session: 'connected',
		active_route: { gateway: '192.0.2.1', interface_name: 'ether1', distance: 1 },
		routes: [{ gateway: '192.0.2.1', active: true, distance: 1, interface_name: 'ether1' }],
		forward_rules: [],
		leases: [],
		devices: [{ id: 'aabbccddeeff', mac: 'AA:BB:CC:DD:EE:FF', address: '192.0.2.20', name: 'phone' }],
	});
	const state = deviceStateFromSnapshot(router, snapshot, 'ffffffffffff');
	expect(state.type).toBe('missing');
});
