import { loadDevice, type DeviceResolved, type DeviceState } from '#lib/routers/reading.ts';

export type { DeviceResolved, DeviceState };

export async function load({ fetch, params }): Promise<{ state: DeviceState }> {
	const state = await loadDevice(fetch, params.id, params.mac);
	return { state };
}
