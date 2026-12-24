
FROM node:24-bookworm-slim
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund
COPY --chown=node:node . .
RUN mkdir -p /app/data && chown node:node /app/data
USER node
ENV OVERLINE_DATA=/app/data
ENV OVERLINE_HOST=0.0.0.0
CMD ["node", "start.mjs"]
