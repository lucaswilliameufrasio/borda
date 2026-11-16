import { loadRouter, type DetailState } from '#lib/routers/reading.ts';

export type { DetailState };

export async function load({ fetch, params }): Promise<{ state: DetailState }> {
	const state = await loadRouter(fetch, params.id);
	return { state };
}
