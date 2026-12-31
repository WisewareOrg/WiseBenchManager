import { redirect } from '@sveltejs/kit';

/** The old history page is the builds page now. */
export const load = (): never => redirect(308, '/builds');
