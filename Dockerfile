# bdpan-headless 容器镜像：纯 Go 引擎 + BaiduPCS-Go，无桌面依赖
# 构建:  docker build -t bdpan-headless .
# 运行:  见 docker-compose.yml

# ---------- 构建阶段 ----------
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/bdpan-headless ./cmd/bdpan-headless

# ---------- 运行阶段 ----------
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata unzip curl bash util-linux
ARG BPCS_VERSION=v4.0.2
ARG TARGETARCH=amd64
RUN curl -fsSL -o /tmp/bpcs.zip \
      "https://github.com/qjfoidnh/BaiduPCS-Go/releases/download/${BPCS_VERSION}/BaiduPCS-Go-${BPCS_VERSION}-linux-${TARGETARCH}.zip" \
    && unzip -j /tmp/bpcs.zip "*/BaiduPCS-Go" -d /usr/local/bin/ \
    && chmod +x /usr/local/bin/BaiduPCS-Go && rm /tmp/bpcs.zip

COPY --from=build /out/bdpan-headless /usr/local/bin/bdpan-headless

# HOME 指向 /config：BaiduPCS-Go 登录态与任务配置都在同一个持久卷里
ENV HOME=/config TZ=Australia/Sydney
VOLUME ["/config", "/data", "/logs"]
ENTRYPOINT ["bdpan-headless"]
# 默认内置调度器；一次性跑用: docker run ... bdpan-headless sync --all
CMD ["daemon"]
