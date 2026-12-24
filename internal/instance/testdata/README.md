`history/schema-NN.db.gz` are databases of an invented household, each written by the program of the time when `NN` was its newest schema. They are stored without encryption, because encrypted ones cannot be compressed. `TestEveryEarlierSchema` updates each of them.

Before you add a migration, run `make history` with the program as it is, and check in the new file. The older ones were made with the same tool and the last commit with each schema.
