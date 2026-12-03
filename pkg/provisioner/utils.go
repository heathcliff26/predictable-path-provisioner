package provisioner

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/sig-storage-lib-external-provisioner/v13/controller"
)

func newStorageConfig(sc *storagev1.StorageClass) (storageConfig, error) {
	basePath, ok := sc.Parameters[parameterBasePath]
	if !ok {
		basePath = DefaultBasePath
	}
	err := validateBasePath(basePath)
	if err != nil {
		return storageConfig{}, fmt.Errorf("invalid storage class parameters: %w", err)
	}
	pathTemplate, ok := sc.Parameters[parameterPathTemplate]
	if !ok {
		pathTemplate = defaultPathTemplate
	}
	err = validatePathTemplate(pathTemplate)
	if err != nil {
		return storageConfig{}, fmt.Errorf("invalid storage class parameters: %w", err)
	}

	return storageConfig{
		BasePath:     basePath,
		PathTemplate: pathTemplate,
	}, nil
}

func createFilePath(cfg storageConfig, pvc *corev1.PersistentVolumeClaim) string {
	volume := evalPathTemplate(cfg.PathTemplate, pvc)
	return filepath.Join(cfg.BasePath, volume)
}

func evalPathTemplate(template string, pvc *corev1.PersistentVolumeClaim) string {
	values := map[string]string{
		templateKeyPVCNamespace: pvc.Namespace,
		templateKeyPVCName:      pvc.Name,
		templateKeyPVCUID:       string(pvc.UID),
	}
	volume := template
	for k, v := range values {
		volume = strings.ReplaceAll(volume, k, v)
	}
	return volume
}

func validateBasePath(basePath string) error {
	if basePath == "" {
		return fmt.Errorf("basePath is required")
	}
	if !filepath.IsAbs(basePath) {
		return fmt.Errorf("basePath must be an absolute path")
	}
	return nil
}

func validatePathTemplate(pathTemplate string) error {
	if pathTemplate == "" {
		return fmt.Errorf("pathTemplate is required")
	}
	volume := evalPathTemplate(pathTemplate, &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-pvc",
			Namespace: "test-namespace",
			UID:       types.UID("12345"),
		},
	})

	if filepath.Join(DefaultBasePath, volume) != fmt.Sprintf("%s/%s", DefaultBasePath, volume) {
		return fmt.Errorf("pathTemplate must evaluate to a relative path located within basePath")
	}
	return nil
}

func isForCurrentNode(nodeName string, affinity *corev1.VolumeNodeAffinity) bool {
	if affinity == nil || affinity.Required == nil {
		return false
	}
	if len(affinity.Required.NodeSelectorTerms) != 1 {
		return false
	}
	terms := affinity.Required.NodeSelectorTerms[0]
	if len(terms.MatchExpressions) != 1 {
		return false
	}
	expr := terms.MatchExpressions[0]
	if len(expr.Values) != 1 {
		return false
	}
	return expr.Key == "kubernetes.io/hostname" && expr.Operator == corev1.NodeSelectorOpIn && expr.Values[0] == nodeName
}

func getProvisionerName() string {
	name := os.Getenv(envProvisionerName)
	if name == "" {
		return defaultProvisionerName
	}
	return name
}

func generatePVCHash(pvc *corev1.PersistentVolumeClaim, path string) string {
	s := fmt.Sprintf("%s/%s;%s", pvc.Namespace, pvc.Name, path)
	hash := sha256.Sum256([]byte(s))
	return hex.EncodeToString(hash[:31]) // Drop the last byte to make it less than 63 characters long
}

func createClaimRef(pvc *corev1.PersistentVolumeClaim) *corev1.ObjectReference {
	return &corev1.ObjectReference{
		APIVersion:      pvc.APIVersion,
		Kind:            pvc.Kind,
		Namespace:       pvc.Namespace,
		Name:            pvc.Name,
		UID:             pvc.UID,
		ResourceVersion: pvc.ResourceVersion,
	}
}

func getPVName(opts controller.ProvisionOptions, cfg storageConfig) string {
	if opts.StorageClass.ReclaimPolicy == nil || *opts.StorageClass.ReclaimPolicy == corev1.PersistentVolumeReclaimDelete {
		return opts.PVName
	}
	if strings.Contains(cfg.PathTemplate, templateKeyPVCUID) {
		return opts.PVName
	}

	name := fmt.Sprintf("%s-pvc-%s", opts.PVC.Namespace, opts.PVC.Name)
	if len(name) > 253 {
		slog.Info("Derived Volume name is longer than 253 characters, falling back to recommended name", slog.String("derived", name), slog.String("recommended", opts.PVName))
		return opts.PVName
	}
	return name
}
