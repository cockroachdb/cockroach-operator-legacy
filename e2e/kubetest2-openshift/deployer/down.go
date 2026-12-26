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

package deployer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"k8s.io/klog/v2"
	"sigs.k8s.io/kubetest2/pkg/process"
)

// Down destroys a openshift cluster, deletes the
// IAM user that was used to create the cluster,
// unless DoNotDeleteSA and also deletes the tokens and folders.
func (d *deployer) Down() error {

	if d.ClusterName == "" {
		return errors.New("flag cluster-name is not set")
	}

	if d.skipDown {
		klog.Infof("not destroying openshift cluster '%s', it existed before this run", d.ClusterName)
		return nil
	}

	baseDir := d.getBaseDir()
	meta := filepath.Join(baseDir, "metadata.json")

	// openshift-install writes metadata.json before it creates anything, so without it
	// there is no cluster to destroy. Remove the directory, or the next Up fails on it.
	if _, err := os.Stat(baseDir); err == nil && !fileExists(meta) {
		klog.Infof("openshift cluster '%s' was never created, only cleaning up", d.ClusterName)
		if err := os.RemoveAll(baseDir); err != nil {
			klog.Errorf("unable to delete the base directory: %v", err)
			return err
		}
		return d.deleteServiceAccount()
	}

	// If we have a service account token defined make sure it exists
	// otherwise check that the service account token that was
	// created during the Up() func exists.
	if d.ServiceAccountToken != "" && !fileExists(d.ServiceAccountToken) {
		return errors.New("the sa-token flag is set incorrectly and does not point to a file")
	} else if !fileExists(d.getServiceAccountToken()) {
		return fmt.Errorf("unable to find the service account tocken: %s", d.getServiceAccountToken())
	}

	// check that the openshift-intall files exist
	if !fileExists(meta) {
		return fmt.Errorf(
			"unable to access metadata.json file: %s, do not have the directory for openshift-install to run",
			meta,
		)
	}

	args := []string{
		"destroy", "cluster",
		"--dir", baseDir,
		// TODO make this configurable
		//		"--log-level=debug",
	}

	os.Setenv("GOOGLE_CREDENTIALS", d.getServiceAccountToken())
	// we want to see the output so use process.ExecJUnit
	if err := process.ExecJUnit("openshift-install", args, os.Environ()); err != nil {
		klog.Errorf("unable to destroy openshift cluster: %v", err)
		os.Unsetenv("GOOGLE_CREDENTIALS")
		return err
	}
	os.Unsetenv("GOOGLE_CREDENTIALS")

	if err := os.RemoveAll(baseDir); err != nil {
		klog.Errorf("unable to delete the base directory: %v", err)
		return err
	}

	return d.deleteServiceAccount()
}

// deleteServiceAccount deletes the IAM user and its token, unless DoNotDeleteSA is set.
func (d *deployer) deleteServiceAccount() error {
	if d.DoNotDeleteSA {
		return nil
	}

	args := []string{
		"iam",
		"service-accounts",
		"delete",
		d.getServiceAccountEmail(),
		"--project", d.GCPProjectId,
		"--quiet",
	}

	if err := process.ExecJUnit(gcloud, args, os.Environ()); err != nil {
		klog.Errorf("unable to remove service account: %v", err)
		return err
	}

	if err := os.RemoveAll(d.getServiceAccountTokenDir()); err != nil {
		klog.Errorf("unable to delete the service account directory: %v", err)
		return err
	}

	return nil
}
