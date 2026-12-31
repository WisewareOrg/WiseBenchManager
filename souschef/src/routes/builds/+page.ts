export const load = async ({ parent }) => {
	const { boardPrefix } = await parent();
	return { boardPrefix };
};
