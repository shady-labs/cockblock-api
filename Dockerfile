FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go run -buildvcs=false ./cmd/build

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /src/server /server
USER 65532:65532
ENV OVERLINE_HOST=0.0.0.0 PORT=4388
EXPOSE 4388
ENTRYPOINT ["/server"]
