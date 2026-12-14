# 技能执行沙箱
#
# 一次性容器：runner 创建容器、docker cp 导入工作区、start -a 执行、取回 output/result.json。
# 镜像里预装好 OpenCode CLI、Python 依赖和 LibreOffice，任务执行时不再安装任何东西。
#
# 构建：
#   docker build -t nwbd-sandbox:latest deploy/sandbox
#
# 覆盖国内镜像源：
#   docker build --build-arg NPM_REGISTRY=https://registry.npmmirror.com -t nwbd-sandbox:latest deploy/sandbox

FROM node:22-bookworm-slim

ARG APT_MIRROR=http://mirrors.aliyun.com/debian
ARG PIP_INDEX=https://mirrors.aliyun.com/pypi/simple
ARG NPM_REGISTRY=https://registry.npmmirror.com
ARG OPENCODE_VERSION=2.0.30

ENV DEBIAN_FRONTEND=noninteractive \
    PYTHONIOENCODING=utf-8 \
    LANG=C.UTF-8 \
    TZ=Asia/Shanghai

# Debian 12 的源在 debian.sources 里；先换成镜像源再装依赖。
RUN if [ -f /etc/apt/sources.list.d/debian.sources ]; then \
        sed -i "s|http://deb.debian.org/debian|${APT_MIRROR}|g" /etc/apt/sources.list.d/debian.sources; \
    fi \
    && apt-get update \
    && apt-get install -y --no-install-recommends \
        python3 python3-pip python3-venv \
        libreoffice-impress libreoffice-writer libreoffice-core \
        graphviz pandoc \
        fonts-noto-cjk fonts-wqy-zenhei fonts-liberation \
        poppler-utils unzip git ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*

# 技能脚本依赖：python-pptx / lxml 克隆引擎，markitdown 读 docx，pymupdf 做 PDF 视觉校验，
# openpyxl 读写 xlsx 采购结果表，pypdf 读取合同技术要求 PDF。
RUN pip3 install --no-cache-dir --break-system-packages \
        -i "${PIP_INDEX}" \
        python-pptx==1.0.2 python-docx==1.1.2 lxml==5.3.0 pillow==11.0.0 \
        pymupdf==1.25.1 "markitdown[docx]==0.1.1" \
        openpyxl==3.1.5 pypdf==5.1.0

# OpenCode CLI：固定版本，任务里不跟最新漂。
RUN npm config set registry "${NPM_REGISTRY}" \
    && npm install -g "@opencode/cli@${OPENCODE_VERSION}" \
    && npm cache clean --force \
    && opencode --version

# 预热 provider 依赖，避免每个任务第一次运行时联网安装 @ai-sdk/openai-compatible。
ENV HOME=/opt/sandbox
RUN mkdir -p /opt/sandbox/.config/opencode /opt/sandbox/.local/share \
    && cat > /opt/sandbox/.config/opencode/opencode.json <<'JSON'
{
  "$schema": "https://opencode.ai/config.json",
  "model": "nwbd/warmup",
  "provider": {
    "nwbd": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "NWBD Model Gateway",
      "options": { "baseURL": "http://127.0.0.1:9/openai/v1", "apiKey": "{env:NWBD_MODEL_KEY}" },
      "models": { "warmup": { "name": "warmup" } }
    }
  }
}
JSON
RUN NWBD_MODEL_KEY=warmup timeout 120 opencode run --standalone --model nwbd/warmup --auto "ping" >/dev/null 2>&1 || true

COPY run.py /app/run.py
COPY chat.py /app/chat.py
COPY entrypoint.sh /app/entrypoint.sh
RUN chmod +x /app/entrypoint.sh

WORKDIR /workspace
ENTRYPOINT ["/app/entrypoint.sh"]
