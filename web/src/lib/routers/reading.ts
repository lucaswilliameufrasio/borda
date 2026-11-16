import { apiBaseUrl } from '#lib/config.ts';
import { createClient } from '#lib/routers/client.ts';
import { detailView, findDevice } from '#lib/routers/parse.ts';
import {
	ApiError,
	type ActiveRoute,
	type DetailView,
	type Device,
	type RouterSummary,
	type Snapshot,
} from '#lib/routers/model.ts';

export type DetailState =
	| { type: 'ready'; router: RouterSummary; reading: Promise<DetailView> }
	| { type: 'error'; message: string };

export type DeviceResolved =
	| { type: 'missing'; router: RouterSummary }
	| {
			type: 'session-failed';
			router: RouterSummary;
			session: 'unreachable' | 'authentication_rejected' | 'locked';
	  }
	| { type: 'ready'; router: RouterSummary; device: Device; activeRoute?: ActiveRoute };

export type DeviceState =
	| { type: 'error'; message: string }
	| { type: 'pending'; router: RouterSummary; reading: Promise<DeviceResolved> }
	| DeviceResolved;

const macPattern = /^[0-9a-f]{12}$/;

type ReadingFetch = (input: string, init?: RequestInit) => Promise<Response>;

export async function loadRouter(fetch: ReadingFetch, id: string): Promise<DetailState> {
	const client = createClient(apiBaseUrl(), fetch);
	try {
		const router = await client.getRouter(id);
		const reading = client.snapshot(id).then((snapshot) => detailView(snapshot));
		const state: DetailState = { type: 'ready', router, reading };
		return state;
	} catch (error) {
		let message = '';
		if (error instanceof ApiError) {
			message = error.message;
		}
		const state: DetailState = { type: 'error', message };
		return state;
	}
}

export function deviceStateFromSnapshot(
	router: RouterSummary,
	snapshot: Snapshot,
	mac: string,
): DeviceResolved {
	if (
		snapshot.session === 'unreachable' ||
		snapshot.session === 'authentication_rejected' ||
		snapshot.session === 'locked'
	) {
		return { type: 'session-failed', router, session: snapshot.session };
	}
	const device = findDevice(snapshot.devices, mac);
	if (device === undefined) {
		return { type: 'missing', router };
	}
	const ready: DeviceResolved = { type: 'ready', router, device };
	if (snapshot.activeRoute !== undefined) {
		ready.activeRoute = snapshot.activeRoute;
	}
	return ready;
}

export async function loadDevice(fetch: ReadingFetch, id: string, mac: string): Promise<DeviceState> {
	const client = createClient(apiBaseUrl(), fetch);
	try {
		const router = await client.getRouter(id);
		if (!macPattern.test(mac)) {
			return { type: 'missing', router };
		}
		const reading = client.snapshot(id).then((snapshot) => {
			return deviceStateFromSnapshot(router, snapshot, mac);
		});
		return { type: 'pending', router, reading };
	} catch (error) {
		let message = '';
		if (error instanceof ApiError) {
			message = error.message;
		}
		return { type: 'error', message };
	}
}
