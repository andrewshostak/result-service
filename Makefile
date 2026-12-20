update-mocks:
	# alias
	mockery --name=AliasRepository --dir internal/app/alias --output internal/app/alias/mocks --case snake
	mockery --name=ProviderTeamRepository --dir internal/app/alias --output internal/app/alias/mocks --case snake
	mockery --name=ProviderClient --dir internal/app/alias --output internal/app/alias/mocks --case snake
	mockery --name=Logger --dir internal/app/alias --output internal/app/alias/mocks --case snake
    # match
	mockery --name=AliasRepository --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=MatchRepository --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=ProviderTeamRepository --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=ProviderMatchRepository --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=CheckResultTaskRepository --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=ResultProvider --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=MatchProvider --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=SubscriptionRepository --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=TaskClient --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=Logger --dir internal/app/match --output internal/app/match/mocks --case snake
	mockery --name=TeamFixturesGetter --dir internal/app/match/fotmobscraping --output internal/app/match/fotmobscraping/mocks --case snake
	mockery --name=MatchesGetter --dir internal/app/match/fotmob --output internal/app/match/fotmob/mocks --case snake
	mockery --name=HTTPManager --dir internal/adapters/http/client/fotmob --output internal/adapters/http/client/fotmob/mocks --case snake
	mockery --name=SignatureProvider --dir internal/adapters/http/client/fotmob --output internal/adapters/http/client/fotmob/mocks --case snake
	mockery --name=HTTPManager --dir internal/adapters/http/client/fotmobscraping --output internal/adapters/http/client/fotmobscraping/mocks --case snake
	# subscription
	mockery --name=AliasRepository --dir internal/app/subscription --output internal/app/subscription/mocks --case snake
	mockery --name=NotifierClient --dir internal/app/subscription --output internal/app/subscription/mocks --case snake
	mockery --name=MatchRepository --dir internal/app/subscription --output internal/app/subscription/mocks --case snake
	mockery --name=SubscriptionRepository --dir internal/app/subscription --output internal/app/subscription/mocks --case snake
	mockery --name=TaskClient --dir internal/app/subscription --output internal/app/subscription/mocks --case snake
	mockery --name=Logger --dir internal/app/subscription --output internal/app/subscription/mocks --case snake
	# clients
	mockery --name=CloudTasksClient --dir internal/adapters/http/client/task --output internal/adapters/http/client/task/mocks --case snake
	# handler
	mockery --name=AliasService --dir internal/adapters/http/server/handler --output internal/adapters/http/server/handler/mocks --case snake
	mockery --name=MatchService --dir internal/adapters/http/server/handler --output internal/adapters/http/server/handler/mocks --case snake
	mockery --name=SubscriptionService --dir internal/adapters/http/server/handler --output internal/adapters/http/server/handler/mocks --case snake
	mockery --name=ResultCheckerService --dir internal/adapters/http/server/handler --output internal/adapters/http/server/handler/mocks --case snake
	mockery --name=SubscriberNotifierService --dir internal/adapters/http/server/handler --output internal/adapters/http/server/handler/mocks --case snake
	# middleware
	mockery --name=GoogleTokenValidator --dir internal/infra/http/server/middleware --output internal/infra/http/server/middleware/mocks --case snake

functional-tests:
	go test -v -count=1 -tags functional ./functionaltests/...

unit-tests:
	go test -count=1 -race ./...

.PHONY: update-mocks unit-tests functional-tests