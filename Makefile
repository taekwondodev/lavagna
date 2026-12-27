install:
	CGO_ENABLED=0 go build -trimpath -o "$(HOME)/.local/bin/lavagna" .

uninstall:
	rm -f "$(HOME)/.local/bin/lavagna"

install-skill:
	mkdir -p "$(HOME)/.agents/skills"
	ln -sfn "$(CURDIR)/skills/lavagna" "$(HOME)/.agents/skills/lavagna"

uninstall-skill:
	rm -f "$(HOME)/.agents/skills/lavagna"

.PHONY: install uninstall install-skill uninstall-skill
