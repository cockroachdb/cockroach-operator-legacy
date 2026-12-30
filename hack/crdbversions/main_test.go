/*
Copyright 2026 The Cockroach Authors

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    https://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"sigs.k8s.io/yaml"
)

func TestDotsToUndescore(t *testing.T) {
	tests := []struct {
		version  string
		expected string
	}{
		{"1.2.3", "1_2_3"},
		{"1.2.3+test.01", "1_2_3+test_01"},
		{"1.2.3-alpha.-1", "1_2_3-alpha_-1"},
	}

	for _, tc := range tests {
		require.Equal(t, tc.expected, dotsToUnderscore(tc.version))
	}
}

func TestReadCrdbVersions(t *testing.T) {
	s := `
CrdbVersions:
  - tag: v21.2.0
  - tag: v21.1.0
  - tag: v21.1.1
  - tag: v20.1.11`
	versions, err := readCrdbVersions(strings.NewReader(s))
	require.NoError(t, err)

	expected := []string{"v20.1.11", "v21.1.0", "v21.1.1", "v21.2.0"}
	got := make([]string, len(expected))
	for idx, v := range versions {
		got[idx] = v.Tag
	}

	require.ElementsMatch(t, expected, got)
}

func TestGenerateTemplateData(t *testing.T) {
	versions := []string{"1.2.1", "1.2.2", "1.2.3"}
	var crdbVersions []crdbVersion
	for _, r := range versions {
		crdbVersions = append(crdbVersions, crdbVersion{Tag: r, RedhatImage: "image:" + r})
	}

	data, err := generateTemplateData(crdbVersions, "2.0.1", "cockroachdb/cockroach-operator")
	require.NoError(t, err)
	require.Len(t, data.CrdbVersions, len(crdbVersions))
	require.Equal(t, "1.2.3", data.LatestStableCrdbVersion)
	require.Equal(t, "2.0.1", data.OperatorVersion)
}

func TestGenerateFile(t *testing.T) {
	versions := []string{"1.2.3", "1.2.3+test.01", "1.2.3-alpha.-1"}
	var data templateData
	for _, r := range versions {
		data.CrdbVersions = append(data.CrdbVersions, crdbVersion{Tag: r})
	}

	// test custom function
	tplText := "{{range .CrdbVersions}}{{ underscore .Tag }} {{end}}"
	expected := "1_2_3 1_2_3+test_01 1_2_3-alpha_-1 "

	var output bytes.Buffer
	require.NoError(t, generateFile("name", tplText, &output, data))
	require.Equal(t, expected, output.String())
}

// TestTemplatesWithoutRedHatImage checks that a version without a Red Hat image is left
// out of the OpenShift files only.
func TestTemplatesWithoutRedHatImage(t *testing.T) {
	const redhatImage = "registry.connect.redhat.com/cockroachdb/cockroach@sha256:abc"
	data, err := generateTemplateData([]crdbVersion{
		{Tag: "v26.4.0", Image: "cockroachdb/cockroach:v26.4.0", RedhatImage: redhatImage},
		{Tag: "v26.4.1", Image: "cockroachdb/cockroach:v26.4.1"},
	}, "2.0.1", "cockroachdb/cockroach-operator")
	require.NoError(t, err)

	render := func(name string) []byte {
		tpl, err := os.ReadFile(filepath.Join("..", "..", "config", "templates", name))
		require.NoError(t, err)
		var out bytes.Buffer
		require.NoError(t, generateFile(name, string(tpl), &out, data))
		return out.Bytes()
	}
	relatedImages := func(deployment []byte) map[string]string {
		var d appsv1.Deployment
		require.NoError(t, json.Unmarshal(deployment, &d))
		images := make(map[string]string)
		for _, env := range d.Spec.Template.Spec.Containers[0].Env {
			if strings.HasPrefix(env.Name, "RELATED_IMAGE_COCKROACH_v") {
				images[env.Name] = env.Value
			}
		}
		return images
	}

	manager, err := yaml.YAMLToJSON(render("deployment_image.yaml.in"))
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"RELATED_IMAGE_COCKROACH_v26_4_0": "cockroachdb/cockroach:v26.4.0",
		"RELATED_IMAGE_COCKROACH_v26_4_1": "cockroachdb/cockroach:v26.4.1",
	}, relatedImages(manager))

	// The bundle applies this patch to the deployment above, so the patch has to remove
	// the Docker Hub image too.
	patch, err := yaml.YAMLToJSON(render("deployment_patch.yaml.in"))
	require.NoError(t, err)
	openshift, err := strategicpatch.StrategicMergePatch(manager, patch, appsv1.Deployment{})
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"RELATED_IMAGE_COCKROACH_v26_4_0": redhatImage,
	}, relatedImages(openshift))

	var csv struct {
		Spec struct {
			RelatedImages []struct{ Name, Image string }
		}
	}
	require.NoError(t, yaml.Unmarshal(render("csv.yaml.in"), &csv))
	require.Equal(t, []struct{ Name, Image string }{
		{"RELATED_IMAGE_COCKROACH_v26_4_0", redhatImage},
		{"RELATED_IMAGE_COCKROACH_OPERATOR", "RH_COCKROACH_OP_IMAGE_PLACEHOLDER"},
	}, csv.Spec.RelatedImages)

	// The bundle includes the TLS example, so it needs a version the bundle supports.
	require.Contains(t, string(render("crdb-tls-example.yaml.in")), "cockroachDBVersion: v26.4.0\n")
	require.Contains(t, string(render("example.yaml.in")), "name: cockroachdb/cockroach:v26.4.1\n")
}

func TestGenerateTemplateDataNeedsRedHatImage(t *testing.T) {
	_, err := generateTemplateData([]crdbVersion{{Tag: "v26.4.1"}}, "2.0.1", "cockroachdb/cockroach-operator")
	require.ErrorContains(t, err, "no CockroachDB version has a Red Hat image")
}
