#!/usr/bin/env bash

# Copyright 2026 The Cockroach Authors
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     https://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.
set -euo pipefail

BUILD_WORKSPACE_DIRECTORY="${PWD}"
source hack/bundle.sh

test_digest="sha256:0123abcd"
lookup_status=0

# Stand in for the docker CLI.
docker() {
  if [[ "${*:1:3}" != "buildx imagetools inspect" ]]; then
    echo "unexpected docker call: $*" >&2
    return 1
  fi
  echo "${test_digest}"
  return "${lookup_status}"
}

expect_pinned() {
  local got
  got="$(pin_image "${1}")"
  if [[ "${got}" != "${2}" ]]; then
    echo "FAIL: pin_image ${1}: got '${got}', want '${2}'" >&2
    exit 1
  fi
}

expect_pinned team/operator:v1 "team/operator@${test_digest}"
expect_pinned localhost:5000/operator:v1 "localhost:5000/operator@${test_digest}"
expect_pinned "team/operator@${test_digest}" "team/operator@${test_digest}"

# The lookup fails if the image isn't published or docker isn't logged in.
lookup_status=1
if pin_image team/operator:v1; then
  echo "FAIL: pin_image succeeded without a digest" >&2
  exit 1
fi
