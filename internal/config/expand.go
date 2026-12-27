package config

import "strconv"

// expandTemplates adds the job of every template the accounts list
// (Account.spec.templates): <account>.<template>, the name of an implicit
// parent, which no Job document can have. A Job of the same account and
// template replaces the entry. Entries that are not valid get no job:
// validateSemantics reports them.
func expandTemplates(cfg *Config) {
	type key struct{ account, template Name }
	providers := make(map[Name]Name, len(cfg.JobTemplates))
	for _, t := range cfg.JobTemplates {
		providers[t.Metadata.Name] = t.Spec.Provider
	}
	declared := map[key]bool{}
	for _, j := range cfg.Jobs {
		declared[key{j.Spec.Account, j.Spec.Template}] = true
	}
	for _, a := range cfg.Accounts {
		for i, template := range a.Spec.Templates {
			k := key{a.Metadata.Name, template}
			if declared[k] || providers[template] != a.Spec.Provider {
				continue
			}
			declared[k] = true
			cfg.Jobs = append(cfg.Jobs, &Job{
				APIVersion: APIVersion,
				Kind:       string(KindJob),
				Metadata:   ObjectMeta{Name: k.account + "." + k.template},
				Spec:       JobSpec{Account: k.account, Template: k.template},
				Source:     a.Source.within("spec", "templates", strconv.Itoa(i)),
			})
		}
	}
}
