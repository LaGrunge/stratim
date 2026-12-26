// Release binaries: cross-compiled server, agent, cli, packages, checksums.
local ci = import 'ci.libsonnet';
local s = import 'stratim.libsonnet';

// cspell:words bindata netgo
// A step names what it needs of others (inputs): a restart runs those that
// failed, and takes what the others built.
local goStep(name, commands, extra) = ci.prepared(ci.goStep(name, commands, extra));

// the UI, built: what the server embeds
local buildUI = ci.pnpmStep('build-web-next', 'web-next/', ['pnpm install --frozen-lockfile', 'pnpm build'], ci.alone { outputs: { dist: ci.kept('web-next/dist') } });
local ui = { inputs: ['build-web-next/dist'] };

// built(what): the packages of a program, and the binary build-deb-rpm packs
local packages = { packages: ci.kept('dist/*.{tar.gz,zip,deb,rpm}') };
local built(what) = { outputs: packages { binary: ci.kept('dist/%s/linux_amd64' % what) } };

// on(paths): a release, and a pull request that changes how binaries are made, or paths
local on(paths) = [
  s.when.tag(),
  s.when.pull_request() + { branch: '${CI_REPO_DEFAULT_BRANCH}', path: ['Makefile', ci.retryScript] + paths + ci.config(std.thisFile) },
];
// The UI is in the server alone: a change of it does not build the agent and the CLI,
// 22 builds that write 2 GB each.
local tools = { when: on([]) };

{
  when: on(['web-next/**']),

  steps: [
    buildUI,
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
    } + ui + built('server')),
    goStep('build-tarball', ['make build-tarball'], ui { outputs: packages }),
    goStep('build-agent', ['apt update', 'apt install -y zip', 'make release-agent'], built('agent') + tools),
    goStep('build-cli', ['apt update', 'apt install -y zip', 'make release-cli'], built('cli') + tools),
    ci.goStep('build-deb-rpm', ['make bundle-server'], { inputs: ['cross-compile-server/binary'], outputs: packages }),
    ci.goStep('build-deb-rpm-tools', ['make bundle-agent bundle-cli'], { inputs: ['build-agent/binary', 'build-cli/binary'], outputs: packages } + tools),
    ci.goStep('checksums', ['make release-checksums', 'ls -la dist/*.*', 'cat dist/checksums.txt'], {
      inputs: ['*/packages'],
      outputs: { checksums: ci.kept('dist/checksums.txt') },
    }),
  ],
}
