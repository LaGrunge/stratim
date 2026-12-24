// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// The config of the pipelines, for GET /api/v2/pipelines/{id}/config: two
// files, one of them with a key that is none; and who canceled a pipeline.
import type { Canceled, PipelineConfig, PipelineSummary } from '../src/lib/api/types.ts';

const BUILD = `when:
  - event: [push, pull_request]
  - event: cron
    cron: nightly

labels:
  platform: linux/amd64

steps:
  - name: clone
    image: alpine/git:2.49.0
    commands:
      - git clone --depth 1 --branch release-1.12.0 --progress https://github.com/google/googletest googletest

  - name: build
    image: ubuntu:24.04
    depends_on: [clone]
    environment:
      DEBIAN_FRONTEND: noninteractive
      AWS_ACCESS_KEY_ID:
        from_secret: aws_access_key_id
      AWS_SECRET_ACCESS_KEY:
        from_secret: aws_secret_access_key
    commands:
      - apt-get update
      - apt-get install -y --no-install-recommends ca-certificates git g++ make cmake libboost-dev python3-venv
      - cmake -S ci -B build -DCMAKE_BUILD_TYPE=RelWithDebInfo -DCMAKE_CXX_FLAGS=-fdiagnostics-color=always
      - cmake --build build --parallel 4
      - ctest --test-dir build --output-on-failure

  - name: unit-tests
    image: ubuntu:24.04
    depends_on: [build]
    commands:
      - ./build/counting_allocator --gtest_color=yes
      - ./build/poolallocator --gtest_color=yes

  - name: cmapi-test
    image: python:3.12
    depends_on: [build]
    directory: cmapi
    commands:
      - pip install -r requirements.txt pytest==8.3.5
      - python -m pytest -v --color=yes cmapi_server/test mcs_node_control/test
`;

const PACKAGING = `when:
  - event: [push, pull_request]

depends_on:
  - build
  - lint

steps:
  - name: source-tarball
    image: alpine/git:2.49.0
    commands:
      - git archive --format=tar.gz --output=columnstore.tar.gz HEAD

  - name: repo-metadata
    image: rockylinux:9
    depends_on: [source-tarball]
    commands:
      - createrepo_c --update repo
      - sha256sum repo/*.rpm > repo/SHA256SUMS

  - name: "smoke: staging"
    image: rockylinux:9
    depends_on: [repo-metadata]
    comands:
      - dnf install -y --repofrompath=staging,./repo MariaDB-columnstore-engine
      - rpm -q MariaDB-columnstore-engine
`;

/** What the linter says of it, as the summary tells it: of the workflow, by the number of the step. */
export const CONFIG_WARNING = {
  type: 'linter',
  message: 'Additional property comands is not allowed',
  is_warning: true,
  file: 'packaging',
  field: 'steps.2.comands',
};

/** As if it were no YAML: that has a file and no field. */
export const CONFIG_ERROR = {
  type: 'compiler',
  message: 'go-yaml load error in parser (while parsing a block mapping) at L21.C5-L24.C4: did not find expected key',
  file: 'packaging',
};

const lineOf = (data: string, text: string) => data.split('\n').findIndex((l) => l.includes(text)) + 1;

export function configOf(p: PipelineSummary): PipelineConfig {
  const files = [
    { name: '.woodpecker/build.yaml', data: BUILD },
    { name: '.woodpecker/packaging.yaml', data: PACKAGING },
  ].map((f) => ({ ...f, lines: f.data.split('\n').length - 1 }));
  const at = (e: { file: string; field?: string }, line: number) => ({
    file: e.file,
    field: e.field ?? '',
    name: `.woodpecker/${e.file}.yaml`,
    line,
  });
  const places = (p.errors ?? []).flatMap((e) =>
    e.file === 'build'
      ? [at({ file: e.file, field: e.field }, lineOf(BUILD, '- name: build'))]
      : e.file === CONFIG_ERROR.file
        ? [at({ file: e.file, field: e.field }, lineOf(PACKAGING, 'comands:'))]
        : [],
  );
  return {
    pipeline_id: p.id,
    repo_id: p.repo_id,
    number: p.number,
    repo: p.repo,
    files,
    ...(places.length && { places }),
    // #4518 stands for a restart of #4509
    ...(p.number === 4518 && {
      restart_of: { number: 4509, same: false, changed: ['.woodpecker/packaging.yaml'] },
    }),
  };
}

/** Who canceled a pipeline, by a word of a test. */
export const canceledBy = (by: string | null): Canceled | undefined =>
  ({
    user: { by: 'user', user: 'LaGrunge' },
    token: { by: 'user', user: 'LaGrunge', token: 'deploy-bot' },
    step: { by: 'step', step: 'lint' },
    newer: { by: 'newer', pipeline: 4518 },
  })[by ?? ''];
