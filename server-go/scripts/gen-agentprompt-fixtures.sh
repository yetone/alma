#!/bin/sh
# Regenerate server-go/internal/settings/testdata/agentprompt_fixtures.json:
# getManagedAgentSystemPrompt / getManagedAgentCatalogPrompt
# (electron/tools/managedAgents.ts, whose database read is replaced by each
# case's stored `agents`) over shared/lib/managedAgents.ts, for
# TestSubagentManagedPrompts.
#   sh server-go/scripts/gen-agentprompt-fixtures.sh          # write the file
#   sh server-go/scripts/gen-agentprompt-fixtures.sh --check  # fail when it is stale
# Needs Node 22.18+ (type stripping); run on a remote runner.
set -eu
[ -f server-go/go.mod ] || { echo "run from the repo root"; exit 2; }
out=server-go/internal/settings/testdata/agentprompt_fixtures.json
tmp=$(mktemp)
node --no-warnings --experimental-strip-types --input-type=module -e "
const m = await import('$(pwd)/shared/lib/managedAgents.ts');
const custom = {
	profiles: [
		{ id: 'developer', name: 'Dev Lead', delegatesTo: ['ops_team-lead', 'researcher', 'Planner'] },
		{ id: 'ghost', name: 'Ghost', enabled: false, summary: 'Hidden.', focus: [] },
		{ name: '中文名', executionMode: 'Explore', summary: '  trimmed summary  ', focus: ['  a  ', 'b', 'a'], prompt: 'Brief\nwith two lines' },
		{ id: 'solo', name: 'Solo', focus: [], delegatesTo: [] },
	],
};
const cases = [
	{ name: 'defaults', agents: null, ids: ['', 'developer', 'Developer', 'nope', 'designer'] },
	{ name: 'disabled', agents: { enabled: false }, ids: ['', 'developer'] },
	{ name: 'no delegation', agents: { allowSubagentDelegation: false }, ids: ['', 'developer'] },
	{ name: 'custom', agents: custom, ids: ['', 'developer', 'ghost', 'solo', 'Solo', m.normalizeAgentId('中文名', '')] },
	{ name: 'advise on', agents: { roleModels: { advise: { model: 'p:m', enabled: true, provider: 'd' } } }, ids: ['', 'independent-advisor'] },
	{ name: 'advise off', agents: { roleModels: { advise: { model: 'p:m', enabled: false, provider: 'd' }, review: { model: 'p:m', enabled: true, provider: 'd' } } }, ids: [''] },
	{ name: 'advise, id taken', agents: { profiles: [{ id: 'independent-advisor', name: 'Mine', enabled: false }], roleModels: { advise: { model: 'p:m', enabled: true, provider: 'd' } } }, ids: [''] },
];
const results = [];
for (const c of cases) {
	// getManagedAgentsSettings: stored.agents || defaults, normalized.
	const settings = m.normalizeManagedAgentsSettings(c.agents || m.createDefaultManagedAgentsSettings());
	for (const id of c.ids) {
		const agentId = id || undefined;
		let profile = '';
		if (agentId && settings.enabled) {
			const p = m.getManagedAgentById(settings, agentId);
			if (p && p.enabled) profile = m.buildManagedAgentSystemPrompt(p, settings);
		}
		const catalog = !settings.enabled || !settings.allowSubagentDelegation ? '' : m.buildManagedAgentCatalog(settings, agentId);
		results.push({ case: c.name, agents: c.agents, agentId: id, profile, catalog });
	}
}
process.stdout.write(JSON.stringify(results, null, 1) + '\n');
" >"$tmp"
if [ "${1:-}" = --check ]; then
	if ! cmp -s "$tmp" "$out"; then
		echo "$out is stale: run sh server-go/scripts/gen-agentprompt-fixtures.sh"
		rm -f "$tmp"
		exit 1
	fi
	rm -f "$tmp"
	exit 0
fi
mkdir -p "$(dirname "$out")"
mv "$tmp" "$out"
