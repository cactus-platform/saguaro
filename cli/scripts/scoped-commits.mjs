// A semantic-release plugin: the version and the notes of the CLI come only from
// commits with the scope cli, or sdk since the SDK is compiled into it.
import { analyzeCommits as analyze } from "@semantic-release/commit-analyzer";
import { generateNotes as notes } from "@semantic-release/release-notes-generator";

const ours = (context) => ({
  ...context,
  commits: context.commits.filter((c) => /^\w+\((cli|sdk)\)!?:/.test(c.message)),
});

export const analyzeCommits = (config, context) => analyze(config, ours(context));
export const generateNotes = (config, context) => notes(config, ours(context));
