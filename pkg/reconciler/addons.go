package reconciler

import (
	"context"
	"fmt"
	"strings"

	"gondolier-operator/api/v1alpha1"
)

func (r *Reconciler) reconcilePostgreSQL(ctx context.Context, ns, platformName, secretName string, gp v1alpha1.GondolierPlatform, baseLabels map[string]string, owners []map[string]any) error {
	if !gp.Spec.PostgreSQL.Enabled || strings.TrimSpace(gp.Spec.PostgreSQL.ExistingSecret) != "" {
		return nil
	}
	resName := platformName + "-postgres"
	labels := copyLabels(baseLabels, map[string]string{"app.kubernetes.io/component": "postgres"})

	img := gp.Spec.PostgreSQL.Image
	if img == "" {
		img = "postgres:16-alpine"
	}
	db := gp.Spec.PostgreSQL.Database
	if db == "" {
		db = "gondolier"
	}
	user := gp.Spec.PostgreSQL.Username
	if user == "" {
		user = "gondolier"
	}

	var dataVol map[string]any
	if size := strings.TrimSpace(gp.Spec.PostgreSQL.StorageSize); size != "" {
		pvcName := resName + "-data"
		pvc := map[string]any{
			"apiVersion": "v1",
			"kind":       "PersistentVolumeClaim",
			"metadata": map[string]any{
				"name":            pvcName,
				"namespace":       ns,
				"labels":          labels,
				"ownerReferences": owners,
			},
			"spec": map[string]any{
				"accessModes": []string{"ReadWriteOnce"},
				"resources": map[string]any{
					"requests": map[string]any{"storage": size},
				},
			},
		}
		if _, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/api/v1/namespaces/%s/persistentvolumeclaims", ns), pvcName, pvc); err != nil {
			return err
		}
		dataVol = map[string]any{"name": "pgdata", "persistentVolumeClaim": map[string]any{"claimName": pvcName}}
	} else {
		dataVol = map[string]any{"name": "pgdata", "emptyDir": map[string]any{}}
	}

	svc := map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name":            resName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"type":     "ClusterIP",
			"selector": labels,
			"ports": []map[string]any{
				{"name": "postgres", "port": int32(5432), "targetPort": "postgres", "protocol": "TCP"},
			},
		},
	}
	if _, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/api/v1/namespaces/%s/services", ns), resName, svc); err != nil {
		return err
	}

	dep := map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": map[string]any{
			"name":            resName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"replicas": int32(1),
			"selector": map[string]any{"matchLabels": labels},
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels},
				"spec": map[string]any{
					"containers": []map[string]any{
						{
							"name":            "postgres",
							"image":           img,
							"imagePullPolicy": "IfNotPresent",
							"ports":           []map[string]any{{"name": "postgres", "containerPort": int32(5432), "protocol": "TCP"}},
							"env": []map[string]any{
								{"name": "POSTGRES_DB", "value": db},
								{"name": "POSTGRES_USER", "value": user},
								{
									"name": "POSTGRES_PASSWORD",
									"valueFrom": map[string]any{
										"secretKeyRef": map[string]any{"name": secretName, "key": "POSTGRES_PASSWORD"},
									},
								},
							},
							"readinessProbe": map[string]any{
								"exec":                map[string]any{"command": []string{"pg_isready", "-U", user, "-d", db}},
								"initialDelaySeconds": 5,
								"periodSeconds":       5,
							},
							"volumeMounts": []map[string]any{
								{"name": "pgdata", "mountPath": "/var/lib/postgresql/data"},
							},
						},
					},
					"volumes": []map[string]any{dataVol},
				},
			},
		},
	}
	_, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments", ns), resName, dep)
	return err
}

func (r *Reconciler) reconcilePrometheus(ctx context.Context, ns, platformName, mode string, gp v1alpha1.GondolierPlatform, baseLabels map[string]string, owners []map[string]any) error {
	if !gp.Spec.Prometheus.Enabled {
		return nil
	}
	resName := platformName + "-prometheus"
	labels := copyLabels(baseLabels, map[string]string{"app.kubernetes.io/component": "prometheus"})

	img := gp.Spec.Prometheus.Image
	if img == "" {
		img = "prom/prometheus:v3.16.0"
	}
	port := gp.Spec.Prometheus.Port
	if port <= 0 {
		port = 9090
	}
	interval := gp.Spec.Prometheus.ScrapeInterval
	if interval == "" {
		interval = "15s"
	}

	var targets []string
	if mode == "monolith" {
		for _, s := range v1alpha1.DefaultServices {
			targets = append(targets, fmt.Sprintf("'%s-monolith:%d'", platformName, s.Port))
		}
	} else {
		for _, s := range v1alpha1.DefaultServices {
			targets = append(targets, fmt.Sprintf("'%s-%s:%d'", platformName, s.Name, s.Port))
		}
	}
	tlsSecret := effectiveTLSSecret(gp)
	var promCfg string
	if tlsSecret != "" {
		promCfg = fmt.Sprintf("global:\n  scrape_interval: %s\nscrape_configs:\n  - job_name: gondolier\n    scheme: https\n    tls_config:\n      ca_file: /etc/gondolier/tls/ca.crt\n      cert_file: /etc/gondolier/tls/tls.crt\n      key_file: /etc/gondolier/tls/tls.key\n    static_configs:\n      - targets: [%s]\n",
			interval, strings.Join(targets, ", "))
	} else {
		promCfg = fmt.Sprintf("global:\n  scrape_interval: %s\nscrape_configs:\n  - job_name: gondolier\n    static_configs:\n      - targets: [%s]\n",
			interval, strings.Join(targets, ", "))
	}

	cmName := resName + "-config"
	cmData := map[string]string{
		"prometheus.yml": promCfg,
	}
	cm := map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]any{
			"name":            cmName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"data": cmData,
	}
	if _, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/api/v1/namespaces/%s/configmaps", ns), cmName, cm); err != nil {
		return err
	}

	svc := map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name":            resName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"type":     "ClusterIP",
			"selector": labels,
			"ports": []map[string]any{
				{"name": "http", "port": port, "targetPort": "http", "protocol": "TCP"},
			},
		},
	}
	if _, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/api/v1/namespaces/%s/services", ns), resName, svc); err != nil {
		return err
	}

	promMounts := []map[string]any{
		{"name": "config", "mountPath": "/etc/prometheus"},
		{"name": "data", "mountPath": "/prometheus"},
	}
	promVolumes := []map[string]any{
		{"name": "config", "configMap": map[string]any{"name": cmName}},
		{"name": "data", "emptyDir": map[string]any{}},
	}
	if tlsSecret != "" {
		promMounts = append(promMounts, map[string]any{"name": "tls", "mountPath": "/etc/gondolier/tls", "readOnly": true})
		promVolumes = append(promVolumes, map[string]any{"name": "tls", "secret": map[string]any{"secretName": tlsSecret}})
	}

	dep := map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": map[string]any{
			"name":            resName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"replicas": int32(1),
			"selector": map[string]any{"matchLabels": labels},
			"template": map[string]any{
				"metadata": map[string]any{
					"labels": labels,
					"annotations": map[string]string{
						"gondolier.io/config-hash": hashStringMap(cmData),
					},
				},
				"spec": map[string]any{
					"containers": []map[string]any{
						{
							"name":            "prometheus",
							"image":           img,
							"imagePullPolicy": "IfNotPresent",
							"args":            []string{"--config.file=/etc/prometheus/prometheus.yml", "--storage.tsdb.path=/prometheus"},
							"ports":           []map[string]any{{"name": "http", "containerPort": port, "protocol": "TCP"}},
							"readinessProbe": map[string]any{
								"httpGet":             map[string]any{"path": "/-/ready", "port": "http"},
								"initialDelaySeconds": 5,
								"periodSeconds":       5,
							},
							"volumeMounts": promMounts,
						},
					},
					"volumes": promVolumes,
				},
			},
		},
	}
	_, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments", ns), resName, dep)
	return err
}

func (r *Reconciler) reconcileIngress(ctx context.Context, ns, platformName, mode string, gp v1alpha1.GondolierPlatform, baseLabels map[string]string, owners []map[string]any) error {
	if !gp.Spec.Ingress.Enabled {
		return nil
	}
	resName := platformName + "-ingress"
	labels := copyLabels(baseLabels, map[string]string{"app.kubernetes.io/component": "ingress"})

	uiSvc := platformName + "-piazza"
	apiSvc := platformName + "-dogana"
	if mode == "monolith" {
		uiSvc = platformName + "-monolith"
		apiSvc = platformName + "-monolith"
	}

	var rules []map[string]any
	var tlsHosts []string
	if h := strings.TrimSpace(gp.Spec.Ingress.UIHost); h != "" {
		tlsHosts = append(tlsHosts, h)
		rules = append(rules, map[string]any{
			"host": h,
			"http": map[string]any{
				"paths": []map[string]any{
					{
						"path":     "/",
						"pathType": "Prefix",
						"backend": map[string]any{
							"service": map[string]any{"name": uiSvc, "port": map[string]any{"number": int32(7100)}},
						},
					},
				},
			},
		})
	}
	if h := strings.TrimSpace(gp.Spec.Ingress.APIHost); h != "" {
		tlsHosts = append(tlsHosts, h)
		rules = append(rules, map[string]any{
			"host": h,
			"http": map[string]any{
				"paths": []map[string]any{
					{
						"path":     "/",
						"pathType": "Prefix",
						"backend": map[string]any{
							"service": map[string]any{"name": apiSvc, "port": map[string]any{"number": int32(7101)}},
						},
					},
				},
			},
		})
	}
	if len(rules) == 0 {
		rules = append(rules, map[string]any{
			"http": map[string]any{
				"paths": []map[string]any{
					{
						"path":     "/",
						"pathType": "Prefix",
						"backend": map[string]any{
							"service": map[string]any{"name": uiSvc, "port": map[string]any{"number": int32(7100)}},
						},
					},
				},
			},
		})
	}

	spec := map[string]any{"rules": rules}
	if cn := strings.TrimSpace(gp.Spec.Ingress.ClassName); cn != "" {
		spec["ingressClassName"] = cn
	}
	if tlsSec := strings.TrimSpace(gp.Spec.Ingress.TLSSecretName); tlsSec != "" && len(tlsHosts) > 0 {
		spec["tls"] = []map[string]any{
			{"secretName": tlsSec, "hosts": tlsHosts},
		}
	}

	meta := map[string]any{
		"name":            resName,
		"namespace":       ns,
		"labels":          labels,
		"ownerReferences": owners,
	}
	if len(gp.Spec.Ingress.Annotations) > 0 {
		meta["annotations"] = gp.Spec.Ingress.Annotations
	}

	ing := map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "Ingress",
		"metadata":   meta,
		"spec":       spec,
	}
	_, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/apis/networking.k8s.io/v1/namespaces/%s/ingresses", ns), resName, ing)
	return err
}

func (r *Reconciler) reconcileBackupCronJob(ctx context.Context, ns, platformName, image, pullPolicy, cmName, secretName string, gp v1alpha1.GondolierPlatform, baseLabels map[string]string, owners []map[string]any) error {
	if !gp.Spec.Backup.Enabled {
		return nil
	}
	resName := platformName + "-backup"
	labels := copyLabels(baseLabels, map[string]string{"app.kubernetes.io/component": "backup"})

	schedule := strings.TrimSpace(gp.Spec.Backup.Schedule)
	if schedule == "" {
		schedule = "0 2 * * *"
	}
	retention := gp.Spec.Backup.RetentionDays
	if retention <= 0 {
		retention = 30
	}

	var backupVol map[string]any
	if size := strings.TrimSpace(gp.Spec.Backup.StorageSize); size != "" {
		pvcName := resName + "-pvc"
		pvc := map[string]any{
			"apiVersion": "v1",
			"kind":       "PersistentVolumeClaim",
			"metadata": map[string]any{
				"name":            pvcName,
				"namespace":       ns,
				"labels":          labels,
				"ownerReferences": owners,
			},
			"spec": map[string]any{
				"accessModes": []string{"ReadWriteOnce"},
				"resources": map[string]any{
					"requests": map[string]any{"storage": size},
				},
			},
		}
		if _, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/api/v1/namespaces/%s/persistentvolumeclaims", ns), pvcName, pvc); err != nil {
			return err
		}
		backupVol = map[string]any{"name": "backups", "persistentVolumeClaim": map[string]any{"claimName": pvcName}}
	} else {
		backupVol = map[string]any{"name": "backups", "emptyDir": map[string]any{}}
	}

	script := fmt.Sprintf("ts=$(date -u +%%Y%%m%%dT%%H%%M%%SZ) && gdl backup export --out=/backups/gondolier-${ts}.json && find /backups -name 'gondolier-*.json' -mtime +%d -delete", retention)

	cj := map[string]any{
		"apiVersion": "batch/v1",
		"kind":       "CronJob",
		"metadata": map[string]any{
			"name":            resName,
			"namespace":       ns,
			"labels":          labels,
			"ownerReferences": owners,
		},
		"spec": map[string]any{
			"schedule":          schedule,
			"concurrencyPolicy": "Forbid",
			"jobTemplate": map[string]any{
				"spec": map[string]any{
					"template": map[string]any{
						"metadata": map[string]any{"labels": labels},
						"spec": map[string]any{
							"restartPolicy": "OnFailure",
							"securityContext": map[string]any{
								"runAsNonRoot":   true,
								"runAsUser":      1000,
								"runAsGroup":     1000,
								"fsGroup":        1000,
								"seccompProfile": map[string]any{"type": "RuntimeDefault"},
							},
							"containers": []map[string]any{
								{
									"name":            "backup",
									"image":           image,
									"imagePullPolicy": pullPolicy,
									"command":         []string{"sh", "-c", script},
									"securityContext": map[string]any{
										"allowPrivilegeEscalation": false,
										"readOnlyRootFilesystem":   true,
										"capabilities":             map[string]any{"drop": []string{"ALL"}},
									},
									"envFrom": []map[string]any{
										{"configMapRef": map[string]any{"name": cmName}},
										{"secretRef": map[string]any{"name": secretName}},
									},
									"volumeMounts": []map[string]any{
										{"name": "backups", "mountPath": "/backups"},
										{"name": "tmp", "mountPath": "/tmp"},
									},
								},
							},
							"volumes": []map[string]any{
								backupVol,
								{"name": "tmp", "emptyDir": map[string]any{}},
							},
						},
					},
				},
			},
		},
	}
	_, err := r.Client.ApplyResource(ctx, fmt.Sprintf("/apis/batch/v1/namespaces/%s/cronjobs", ns), resName, cj)
	return err
}
