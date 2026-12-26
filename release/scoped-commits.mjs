// A semantic-release plugin: the version and the notes of a part come only from
// commits with one of its scopes.
import { analyzeCommits as analyze } from "@semantic-release/commit-analyzer";
import { generateNotes as notes } from "@semantic-release/release-notes-generator";

const ours = ({ scopes }, context) => ({
  ...context,
  commits: context.commits.filter((c) => scopes.includes(/^\w+\(([^)]*)\)!?:/.exec(c.message)?.[1])),
});

export const analyzeCommits = (config, context) => analyze(config, ours(config, context));
export const generateNotes = (config, context) => notes(config, ours(config, context));
