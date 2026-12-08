# Builds the Go core into app/libs/warpcore.aar. Needs: Go, the Android NDK, and gomobile
#   android sdk install ndk/30.0.16248370 && go install golang.org/x/mobile/cmd/gomobile@latest golang.org/x/mobile/cmd/gobind@latest
# CI sets ANDROID_HOME; locally it defaults to Android Studio's SDK folder
ANDROID_HOME ?= $(HOME)/Android/Sdk
NDK ?= $(ANDROID_HOME)/ndk/30.0.16248370
ABIS ?= android/arm64,android/arm
GOBIN := $(shell go env GOPATH)/bin

.PHONY: core
core:
	mkdir -p app/libs  # not in git, and gomobile does not create it
	cd ../../cli && ANDROID_HOME=$(ANDROID_HOME) ANDROID_NDK_HOME=$(NDK) PATH="$(PATH):$(GOBIN)" \
	  gomobile bind -target=$(ABIS) -androidapi 29 -javapkg=info.warplabs.warpdrop.core -trimpath \
	  -ldflags="-s -w -checklinkname=0" -o ../apps/android/app/libs/warpcore.aar ./mobile
	python3 scripts/go_licenses.py ../../cli app/aboutlibraries
