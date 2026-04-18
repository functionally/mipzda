.PHONY: all tidy build run

all: build

build:
	go build -buildvcs=false -o mipzda-server

tidy:
	go mod tidy

run: build
	./mipzda-server
