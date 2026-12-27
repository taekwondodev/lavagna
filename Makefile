install:
	CGO_ENABLED=0 go build -trimpath -o "$(HOME)/.local/bin/lavagna" .
ifeq ($(shell uname),Darwin)
	sh macos/notifier/install.sh "$(HOME)/Applications/Lavagna.app" "$(HOME)/.local/bin/lavagna"
endif

uninstall:
	rm -f "$(HOME)/.local/bin/lavagna"
ifeq ($(shell uname),Darwin)
	-/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -u "$(HOME)/Applications/Lavagna.app"
	rm -rf "$(HOME)/Applications/Lavagna.app"
endif

install-skill:
	mkdir -p "$(HOME)/.agents/skills"
	ln -sfn "$(CURDIR)/skills/lavagna" "$(HOME)/.agents/skills/lavagna"

uninstall-skill:
	rm -f "$(HOME)/.agents/skills/lavagna"

.PHONY: install uninstall install-skill uninstall-skill
