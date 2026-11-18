package main

// releasedDriverSHA256 is the sha256 of every version of each driver SKILL.md
// that fork main shipped while install kept no manifest: from 52aeb82e, which
// added install, to 25ac8808, the last main commit before the manifest. Without
// a manifest, a driver SKILL.md holding one of these is an earlier install's,
// which install may replace; any other is a conflict. Once a repo has a
// manifest it is never consulted, so the list does not grow.
//
// Regenerate (from the repo root) with, for each driver d:
//
//	for c in 52aeb82e $(git log --format=%H 52aeb82e..25ac8808 -- skills/$d/SKILL.md); do git show $c:skills/$d/SKILL.md | sha256sum; done | sort -u
var releasedDriverSHA256 = map[string][]string{
	"super-auto": {
		"1b756c03bc8d0b3490ad2883a609fa3147b51cc272b939d0a09ccf17952509bb",
		"1db916d246055e3c176c4d0f8eb9e9110462e83865af5819205f92e2a85986ea",
		"1f01ea2f6e5b0e74fda3ddd59ec45de1d1604570fbdfd714505d4f0a8a9d6e3f",
		"1f49b26642d0cc9f1251a49e7a09f0b42b60edd31b62bef6df1732dec1e60dca",
		"918e3be0083b9b41f2512d5c57eaff9838bff0b19eda76e7880435a8f3fcfa2a",
		"b367faccaa09797a7049a7f34b54012bf0a3bca34c46d462d71cc307a49aa0fd",
		"e952d1ea449e925da30244746de246447387a201de80d215f9a7ddc84cbde354",
		"f62a2e60b0e1118e8e63df88955017434ec3976f6d1a1f6c34c036cada8e5129",
	},
	"super-code": {
		"189a1f4283b1b55ad540bf6ea16827f5a3ed1a8a488899e8a61a536d8c4de0ff",
		"32bd3ba5cf15f90d25adb68781a9f21b64cdb7decbe5ad97052d2db2ea948fc5",
		"3c1206beeeceaec14fdded5767b19daaf141b2760da8cf5adace86e70e81f1de",
		"53d0abc5eef9f66f9816b4d6f2fd061d4a21b82f8608267c6bd88b8350918352",
		"6c87f6ad39f30b0e01a1bc48e5ddc829045e2ffdd6a05134022d91cb20ebac11",
		"9bf4ffb4dfbcef3a845f7b1895215d74ec127ec14d6e8299265318d05f63bfb5",
		"c29abd1163be875cce2952d0faaa5eb98cca038909174f1d85985e0beadee0f7",
		"ca48f2bf8075fd0ac966a518c6c662828e9f2013637d2587a3e2a14452eb56b0",
		"f1778d8df7e3757d197f35e9c65002830e837916ff724d69223661f97af3d5dd",
	},
	"super-design": {
		"09be88d68a7c267832b87b291b736dc553d64eb8b52b0c86a1f944510c94fa60",
		"32549029962c367c7e6a1ab3cdbf97cf017d8fe255d657547baf25ead973f215",
		"335362d6f7e391a86d502ef0b89feb9ba7fb0a6889a1b6d72a20813f41cd019d",
		"3f9d38978bb8bdc1302d827e0794d7b1320121aaff88dc3beb126dd9b63b82e2",
		"77857863538e952f09e9edc5730696c66a19652d1368f6632b12ebafae8b765d",
		"7b412302aa6b5abd6173f097a69a6ad42f5984d381e15c5f59cd66c5b5249835",
		"969845822fb6c3123827ab5941416b628bad1aedf1f996807f3915f293816398",
		"b6c5a0574a344ea98a6f0c9a0bc1c7f96a6b35459ae3c14b1de50abbe320f75c",
	},
	"super-roast": {
		"35c30145f06342c7b5ed4b038d228e8bdc5182dbad9bfea37bbeb7d34903fd6d",
		"41d8b913fdebec28eaa7db99f9c79a632d2d4fc8ef449380e464a249c5ec62fd",
		"711048207195c15986b7502729e2c5968a83743fa6fbf17303cb887c048ce53a",
		"85347973093572b3758c02b4a99614ded7c94cd728c35a6d1026f8ac008a87f4",
		"90fb4449d918e95f6f44b3f09358506c8afb4bec2575e946f73421f92a41ac1f",
		"942d77782662a7cf2db13133947a4d8ee51245ca0277eee0bb83ebd26a3dd84d",
		"b8a6e84245e34602c3e13248c355f1ab836d3cb5e7b69460e1f3d9fb6efd58fa",
	},
}
