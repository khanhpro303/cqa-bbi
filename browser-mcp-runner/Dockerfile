FROM node:22-bookworm-slim
WORKDIR /app
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/playwright
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts \
    && ./node_modules/.bin/playwright-mcp install-browser --with-deps chromium \
    && chmod -R a+rX /opt/playwright \
    && mkdir -p /var/lib/cqa-browser-mcp/artifacts \
    && chown -R node:node /var/lib/cqa-browser-mcp
COPY server.mjs playwright.mjs remote-guard.cjs ./
USER node
ENV BROWSER_MCP_DATA_DIR=/var/lib/cqa-browser-mcp
EXPOSE 8080
CMD ["node", "server.mjs"]
