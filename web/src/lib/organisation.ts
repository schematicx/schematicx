/** The GitHub owner the sidebar names: the one owner of every repository, or undefined when there is none or several. */
export function organisationOf(repositories: readonly string[]): string | undefined {
  const owners = new Set(repositories.map((repository) => repository.split("/")[0]));
  if (owners.size !== 1) return undefined;
  const [owner] = owners;
  return owner === "" ? undefined : owner;
}
