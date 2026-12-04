# Build with context frontend/ (see docker-compose.yml).
FROM node:24-bookworm AS build

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY . .

ENV VITE_DASHBOARD_BASE=/
ENV VITE_HYSP_LLM_ROUTER_BASE_URL=
ENV VITE_DASHBOARD_API_LOCAL=
ENV VITE_DASHBOARD_API_DEV=
ENV VITE_DASHBOARD_API_BC_PROD=
ENV VITE_DASHBOARD_DEFAULT_ENV=

RUN npm run build

FROM nginx:1.30.1-alpine

RUN apk add --no-cache jq

COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY nginx-map.conf /etc/nginx/conf.d/nginx-map.conf
COPY --from=build /app/dist /usr/share/nginx/html
COPY docker-entrypoint.sh /docker-entrypoint-llm-router-dashboard.sh
RUN chmod +x /docker-entrypoint-llm-router-dashboard.sh

ENTRYPOINT ["/docker-entrypoint-llm-router-dashboard.sh"]
CMD ["nginx", "-g", "daemon off;"]

EXPOSE 80
