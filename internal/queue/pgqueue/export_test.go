package pgqueue

import "database/sql"

// DBForTest exposes the queue's database handle to the external tests.
func DBForTest(q *Queue) *sql.DB { return q.db }
