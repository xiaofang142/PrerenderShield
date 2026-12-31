# Prerender Shield Helm Chart

[Prerender Shield](https://prerender.websitetool.cn) - 企业级 Web 应用中间件，集成 OWASP Top 10 安全防护与智能渲染预热功能。

## 安装

### 添加 Helm 仓库

```bash
# 从本地安装
cd deploy/helm
helm install prerender-shield prerender-shield/
```

### 使用默认配置安装

```bash
helm install prerender-shield ./prerender-shield/
```

### 使用自定义配置安装

```bash
helm install prerender-shield ./prerender-shield/ -f values-production.yaml
```

## 配置

### 主要配置项

| 参数 | 描述 | 默认值 |
|------|------|--------|
| `replicaCount` | 副本数量 | `1` |
| `image.repository` | 镜像仓库 | `prerender-shield/prerender-shield` |
| `image.tag` | 镜像标签 | `latest` |
| `service.type` | 服务类型 | `ClusterIP` |
| `service.apiPort` | API 端口 | `9598` |
| `service.consolePort` | 控制台端口 | `9597` |
| `ingress.enabled` | 启用 Ingress | `false` |
| `redis.enabled` | 启用内置 Redis | `true` |
| `redis.external` | 使用外部 Redis | `false` |
| `persistence.enabled` | 启用持久化 | `true` |
| `persistence.size` | 存储大小 | `10Gi` |

### 高级配置

#### 外部 Redis

```yaml
redis:
  enabled: false
  external: true
  host: "redis-cluster.example.com"
  port: 6379
  password: "your-password"
  database: 0
```

#### Ingress 配置

```yaml
ingress:
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt-prod
    nginx.ingress.kubernetes.io/ssl-redirect: "true"
  hosts:
    - host: prerender.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: prerender-tls
      hosts:
        - prerender.example.com
```

#### 资源限制

```yaml
resources:
  limits:
    cpu: 4000m
    memory: 8Gi
  requests:
    cpu: 1000m
    memory: 2Gi
```

#### 自动扩缩容

```yaml
autoscaling:
  enabled: true
  minReplicas: 2
  maxReplicas: 10
  targetCPUUtilizationPercentage: 70
  targetMemoryUtilizationPercentage: 80
```

## 卸载

```bash
helm uninstall prerender-shield
```

## 升级

```bash
helm upgrade prerender-shield ./prerender-shield/ -f values.yaml
```

## 架构

```
┌─────────────────────────────────────────────────────────────┐
│                    Kubernetes Cluster                        │
├─────────────────────────────────────────────────────────────┤
│  ┌─────────────────┐  ┌─────────────────┐                  │
│  │  Ingress        │  │  Service        │                  │
│  │  (可选)         │  │  ClusterIP      │                  │
│  └────────┬────────┘  └────────┬────────┘                  │
│           │                    │                            │
│  ┌────────▼────────────────────▼────────┐                  │
│  │         Prerender Shield Pod         │                  │
│  │  ┌──────────┐  ┌──────────────────┐ │                  │
│  │  │ API:9598 │  │ Console:9597     │ │                  │
│  │  └──────────┘  └──────────────────┘ │                  │
│  └──────────────────────────────────────┘                  │
│           │                                                │
│  ┌────────▼────────┐                                       │
│  │  Redis Pod       │                                       │
│  │  (或外部Redis)   │                                       │
│  └─────────────────┘                                       │
└─────────────────────────────────────────────────────────────┘
```

## 故障排除

### 检查 Pod 状态

```bash
kubectl get pods -l app.kubernetes.io/name=prerender-shield
```

### 查看日志

```bash
kubectl logs -l app.kubernetes.io/name=prerender-shield
```

### 进入 Pod

```bash
kubectl exec -it $(kubectl get pods -l app.kubernetes.io/name=prerender-shield -o jsonpath='{.items[0].metadata.name}') -- /bin/sh
```

## 许可证

MIT License
