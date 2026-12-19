import { lstatSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { spawnSync } from 'cross-spawn';

const help = `Usage:
  schades init <name>                 Scaffold a Next.js project in a new directory
  schades push                        Push the current branch to origin
  schades push --create <owner/repo>  Create a private GitHub origin and push
  schades --help
  schades --version`;

class CommandError extends Error {
  constructor(message, status = 1) {
    super(message);
    this.status = status;
  }
}

function runCommand(command, args, { cwd, capture = false }) {
  const result = spawnSync(command, args, {
    cwd,
    encoding: 'utf8',
    stdio: capture ? ['ignore', 'pipe', 'pipe'] : 'inherit',
  });
  if (result.error?.code === 'ENOENT') {
    throw new CommandError(`Could not find ${command} on PATH. Install it and try again.`);
  }
  if (result.error) {
    throw new CommandError(`Could not run ${command}: ${result.error.message}`);
  }
  if (result.status !== 0) {
    const detail = result.stderr?.trim() || result.signal || `exit code ${result.status}`;
    throw new CommandError(`${command} failed: ${detail}`, result.status || 1);
  }
  return capture ? result.stdout.replace(/\r?\n$/, '') : '';
}

function init(name, { cwd, run }) {
  if (!name || name.length > 214 || !/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name)) {
    throw new CommandError('Use a project name with lowercase letters, numbers, and hyphens.');
  }
  const directory = join(cwd, name);
  try {
    lstatSync(directory);
    throw new CommandError(`${name} already exists. Choose a new directory name.`);
  } catch (error) {
    if (error.code !== 'ENOENT') throw error;
  }

  run('git', ['--version'], { cwd, capture: true });
  run('npm', [
    'exec', '--yes', '--package=create-next-app@16', '--', 'create-next-app', name,
    '--use-npm', '--disable-git', '--ts', '--app', '--tailwind', '--eslint',
    '--no-src-dir', '--no-agent-feedback', '--yes',
  ], { cwd });
  run('git', ['init', '--initial-branch=main'], { cwd: directory });
}

function push(create, { cwd, run }) {
  if (create !== undefined && !/^[a-z\d][a-z\d-]*\/[a-z\d_.-]+$/i.test(create)) {
    throw new CommandError('Use a GitHub repository in owner/repo format with --create.');
  }
  const root = run('git', ['rev-parse', '--show-toplevel'], { cwd, capture: true });
  const inspect = (args) => run('git', args, { cwd: root, capture: true });
  const branch = inspect(['branch', '--show-current']);
  if (!branch) throw new CommandError('Cannot push a detached HEAD. Switch to a branch first.');
  const ref = `refs/heads/${branch}`;
  try {
    inspect(['rev-parse', '--verify', `${ref}^{commit}`]);
  } catch (error) {
    throw new CommandError(`Commit your changes before pushing.\n${error.message}`, error.status);
  }

  const hasOrigin = inspect(['remote']).split(/\r?\n/).includes('origin');
  if (hasOrigin && create) {
    throw new CommandError('An origin remote already exists. Use schades push to push to it.');
  }
  if (!hasOrigin && !create) {
    throw new CommandError('No origin remote. Add one or run schades push --create <owner/repo>.');
  }
  if (create) {
    run('gh', ['repo', 'create', create, '--private', '--source=.', '--remote=origin'], { cwd: root });
  }
  try {
    run('git', ['push', '--no-follow-tags', '--set-upstream', 'origin', `${ref}:${ref}`], { cwd: root });
  } catch (error) {
    if (!create) throw error;
    throw new CommandError(`${error.message}\nOrigin was created. To retry, run schades push.`, error.status);
  }
}

export function main(args, { cwd = process.cwd(), run = runCommand } = {}) {
  const [command, ...rest] = args;
  if (args.length === 0 || (args.length === 1 && ['--help', '-h', 'help'].includes(command))) {
    console.log(help);
  } else if (command === '--version' && rest.length === 0) {
    console.log(JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')).version);
  } else if (command === 'init') {
    if (rest.length !== 1) throw new CommandError('Usage: schades init <name>');
    init(rest[0], { cwd, run });
  } else if (command === 'push') {
    if (rest.length > 0 && (rest.length !== 2 || rest[0] !== '--create')) {
      throw new CommandError('Usage: schades push [--create <owner/repo>]');
    }
    push(rest[1], { cwd, run });
  } else {
    throw new CommandError('Unknown command or option. Run schades --help.');
  }
}
