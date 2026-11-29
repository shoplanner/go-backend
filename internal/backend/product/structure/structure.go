package structure

// func Register(i do.Injector) {
// 	do.ProvideNamed(i, "product.repo", func(i do.Injector) (*repo.Repo, error) {
// 		return repo.NewRepo(
// 			do.MustInvokeNamed[context.Context](i, "app.context"),
// 			do.MustInvokeNamed[*sql.DB](i, "db"))
// 	})
//
// 	services := i.ListProvidedServices()
// 	for _, service := range services {
// 		service.Service
// 	}
//
// 	do.As[*repo.Repo, repo](i)
//
// 	do.ProvideNamed(i, "product.service", func(i do.Injector) (*service.Service, error) {
// 		return service.NewService(do.MustInvokeNamed(i, "product.repo")), nil
// 	})
// }
