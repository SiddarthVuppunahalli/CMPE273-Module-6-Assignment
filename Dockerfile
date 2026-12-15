FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /lab ./cmd/lab

FROM scratch
COPY --from=build /lab /lab
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/lab"]
CMD ["serve"]
