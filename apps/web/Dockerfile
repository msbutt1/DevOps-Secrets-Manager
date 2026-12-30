# Stage 1: Build the React application. The output is the same for every platform, so it is
# built once, on the builder's own.
FROM --platform=$BUILDPLATFORM node:26.15.1-alpine AS builder

# Set working directory
WORKDIR /app

# Copy package files
COPY package*.json ./

# Install dependencies
RUN npm ci

# Copy source code
COPY . .

# Build argument for API base URL
ARG VITE_API_BASE_URL=/api
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}

# "true" shows the public page at / instead of opening at the login page
ARG VITE_PUBLIC_SITE=false
ENV VITE_PUBLIC_SITE=${VITE_PUBLIC_SITE}
ARG VITE_SITE_URL=
ENV VITE_SITE_URL=${VITE_SITE_URL}

# Build the application
RUN npm run build

# Stage 2: Serve with Nginx
FROM nginx:1.30.9-alpine

# Copy custom nginx configuration
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY nginx-security-headers.conf /etc/nginx/snippets/security-headers.conf

# Copy built assets from builder stage
COPY --from=builder /app/dist /usr/share/nginx/html

# Expose port 80
EXPOSE 80

# Start nginx
CMD ["nginx", "-g", "daemon off;"]
