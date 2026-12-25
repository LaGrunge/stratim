// Release binaries: cross-compiled server, agent, cli, packages, checksums.
local ci = import 'ci.libsonnet';
local s = import 'stratim.libsonnet';

// cspell:words bindata netgo
// A step names what it needs of others (inputs): a restart runs those that
// failed, and takes what the others built.
local goStep(name, commands, extra) = ci.prepared(ci.goStep(name, commands, extra));

// the UI of a directory, built: what the server embeds
local ui(name, dir) = ci.pnpmStep(name, dir + '/', ['pnpm install --frozen-lockfile', 'pnpm build'], ci.alone { outputs: { dist: ci.kept(dir + '/dist') } });
local uis = { inputs: ['build-web/dist', 'build-web-next/dist'] };

// built(what): the packages of a program, and the binary build-deb-rpm packs
local packages = { packages: ci.kept('dist/*.{tar.gz,zip,deb,rpm}') };
local built(what) = { outputs: packages { binary: ci.kept('dist/%s/linux_amd64' % what) } };
local programs = ['cross-compile-server', 'build-agent', 'build-cli'];

{
  when: [
    s.when.tag(),
    s.when.pull_request() + { branch: '${CI_REPO_DEFAULT_BRANCH}', path: ['Makefile', 'web/**', 'web-next/**', ci.retryScript] + ci.config(std.thisFile) },
  ],

  steps: [
    ui('build-web', 'web'),
    // the new UI, embedded beside the old one and served at the root
    ui('build-web-next', 'web-next'),
    ci.prepare(),
    ci.prepared({
      name: 'cross-compile-server',
      image: ci.images.xgo,
      pull: true,
      commands: ['apt update', 'apt install -y tree', 'make cross-compile-server'],
      environment: {
        PLATFORMS: 'linux|arm64/v8;linux|amd64;linux|riscv64;windows|amd64;freebsd|amd64',
        TAGS: 'bindata sqlite sqlite_unlock_notify netgo',
        ARCHIVE_IT: '1',
      },
    } + uis + built('server')),
    goStep('build-tarball', ['make build-tarball'], uis { outputs: packages }),
    goStep('build-agent', ['apt update', 'apt install -y zip', 'make release-agent'], built('agent')),
    goStep('build-cli', ['apt update', 'apt install -y zip', 'make release-cli'], built('cli')),
    ci.goStep('build-deb-rpm', ['make bundle'], {
      inputs: [name + '/binary' for name in programs],
      outputs: packages,
    }),
    ci.goStep('checksums', ['make release-checksums', 'ls -la dist/*.*', 'cat dist/checksums.txt'], {
      inputs: [name + '/packages' for name in programs + ['build-tarball', 'build-deb-rpm']],
      outputs: { checksums: ci.kept('dist/checksums.txt') },
    }),
  ],
}
