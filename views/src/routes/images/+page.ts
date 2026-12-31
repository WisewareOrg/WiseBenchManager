export const load = async ({ parent }) => ({ boardPrefix: (await parent()).boardPrefix });
