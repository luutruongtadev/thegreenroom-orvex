import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import org.camunda.bpm.engine.ProcessEngineConfiguration;
import java.nio.file.*;
import java.util.Map;

// Only run trusted BPMN in an isolated environment. Delegates can execute code.
class Reference {
  public static void main(String[] args) throws Exception {
    var json = new ObjectMapper();
    var suite = json.readTree(Files.readString(Path.of(args[1])));
    var cases = suite.has("Cases") ? suite.get("Cases") : suite.get("cases");
    if (cases == null || !cases.isArray() || cases.isEmpty())
      throw new IllegalArgumentException("Cases required");
    var engine = ProcessEngineConfiguration.createStandaloneInMemProcessEngineConfiguration()
        .setJdbcUrl("jdbc:h2:mem:verify;DB_CLOSE_DELAY=-1").setJobExecutorActivate(false)
        .setHistory("full").setDatabaseSchemaUpdate("true").buildProcessEngine();
    try {
      var repo = engine.getRepositoryService();
      var dep = repo.createDeployment().addString("reference.bpmn", Files.readString(Path.of(args[0]))).deploy();
      var def = repo.createProcessDefinitionQuery().deploymentId(dep.getId()).singleResult();
      var runtime = engine.getRuntimeService();
      var tasks = engine.getTaskService();
      for (var item : cases) {
        var c = (ObjectNode)item;
        var vars = c.has("Variables") ? c.get("Variables") : c.get("variables");
        Map<String,Object> values = json.convertValue(vars, new com.fasterxml.jackson.core.type.TypeReference<Map<String,Object>>() {});
        var id = runtime.startProcessInstanceById(def.getId(), values).getId();
        for (int n = 0; runtime.createProcessInstanceQuery().processInstanceId(id).count() > 0; n++) {
          var task = tasks.createTaskQuery().processInstanceId(id).singleResult();
          if (task == null || n >= 1000) throw new IllegalStateException("Expected a single synchronous user task");
          tasks.complete(task.getId());
        }
        var expected = c.withObject(c.has("Expect") ? "Expect" : "expect");
        expected.remove("Path");
        var path = expected.putArray("path");
        for (var a : engine.getHistoryService().createHistoricActivityInstanceQuery()
            .processInstanceId(id).orderPartiallyByOccurrence().asc().list()) {
          path.add(a.getActivityId());
        }
      }
      json.writerWithDefaultPrettyPrinter().writeValue(Path.of(args[2]).toFile(), suite);
    } finally {
      engine.close();
    }
  }
}
